# SPDX-License-Identifier: GPL-3.0-or-later
<#
.SYNOPSIS
    Install the Windows build environment and build wheelhouse for Windows:
    wheelhouse.exe (the app) and wheelhouse-cli.exe (the command line).

.DESCRIPTION
    1. Installs what is missing, with winget: Git, Go, MSYS2; inside MSYS2
       (UCRT64) the gcc, libusb and pkg-config that cgo needs. What this
       script installs is recorded in build\windows\state.json, so
       scripts\windows-cleanup.ps1 -Tools removes exactly that and nothing
       you had before.
    2. Makes sure the bluewheel submodule is there (its firmware pins are
       embedded) and, with -Recipes, imports the recipes to embed.
    3. Builds dist\windows\wheelhouse.exe (the Win32 GUI, -tags wingui; it
       asks for administrator rights) and dist\windows\wheelhouse-cli.exe,
       each one file: libusb and the GCC runtime are linked in statically,
       and tools\winres links in the manifest, icon and version information.

    Go's caches live in build\windows\cache, not in your profile.

.PARAMETER Recipes
    Recipes to embed: a directory, a .tar.gz, or an https URL of bluewheel
    --emit-recipe output. Without it, recipes already in
    assets\payloads\recipes are used (the build works with none, but then
    there is nothing to install).

.PARAMETER RecipesSha256
    Expected SHA-256 of a -Recipes archive or download.

.PARAMETER SkipInstall
    Don't install anything; use the tools already on PATH.

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File scripts\windows-build.ps1 -Recipes C:\recipes.tar.gz
#>
[CmdletBinding()]
param(
    [string]$Recipes,
    [string]$RecipesSha256,
    [switch]$SkipInstall
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$WinDir = Join-Path $Root 'build\windows'
$StateFile = Join-Path $WinDir 'state.json'
$Cache = Join-Path $WinDir 'cache'
$Dist = Join-Path $Root 'dist\windows'
$Msys = 'C:\msys64'
$Ucrt = Join-Path $Msys 'ucrt64\bin'
$MsysPackages = @('mingw-w64-ucrt-x86_64-gcc', 'mingw-w64-ucrt-x86_64-libusb', 'mingw-w64-ucrt-x86_64-pkgconf')

function Step([string]$text) { Write-Host "==> $text" -ForegroundColor Cyan }

# --- state: what this script installed --------------------------------------

function Read-State {
    if (Test-Path $StateFile) {
        $s = Get-Content $StateFile -Raw | ConvertFrom-Json
        return @{ winget = @($s.winget | Where-Object { $_ }); msys = @($s.msys | Where-Object { $_ }) }
    }
    return @{ winget = @(); msys = @() }
}

function Save-State($state) {
    New-Item -ItemType Directory -Force -Path $WinDir | Out-Null
    $state | ConvertTo-Json | Set-Content -Path $StateFile -Encoding UTF8
}

function Update-Path {
    $machine = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    $user = [Environment]::GetEnvironmentVariable('Path', 'User')
    $env:Path = "$machine;$user"
}

# --- install -----------------------------------------------------------------

function Test-Winget([string]$id) {
    & winget list --exact --id $id --accept-source-agreements --disable-interactivity *> $null
    return $LASTEXITCODE -eq 0
}

function Install-Winget([string]$id, [string]$command, $state) {
    if ($command -and (Get-Command $command -ErrorAction SilentlyContinue)) {
        Write-Host "    ${id}: already available ($command)"
        return
    }
    if (Test-Winget $id) {
        Write-Host "    ${id}: already installed"
        return
    }
    Write-Host "    installing $id"
    & winget install --exact --id $id --silent --accept-package-agreements --accept-source-agreements --disable-interactivity
    if ($LASTEXITCODE -ne 0) { throw "winget install $id failed ($LASTEXITCODE)" }
    $state.winget += $id
    Save-State $state
    Update-Path
}

function Invoke-Msys([string]$command) {
    & (Join-Path $Msys 'usr\bin\bash.exe') -lc $command
    if ($LASTEXITCODE -ne 0) { throw "MSYS2: '$command' failed ($LASTEXITCODE)" }
}

function Install-Environment {
    if (-not (Get-Command winget -ErrorAction SilentlyContinue)) {
        throw 'winget is missing: install "App Installer" from the Microsoft Store, then run this again.'
    }
    $state = Read-State
    Step 'Installing the build tools (winget)'
    Install-Winget 'Git.Git' 'git' $state
    Install-Winget 'GoLang.Go' 'go' $state
    if (Test-Path (Join-Path $Msys 'usr\bin\bash.exe')) {
        Write-Host '    MSYS2.MSYS2: already installed'
    } else {
        Install-Winget 'MSYS2.MSYS2' $null $state
    }

    Step 'Installing gcc, libusb and pkg-config in MSYS2 (UCRT64)'
    $env:MSYSTEM = 'UCRT64'
    $env:CHERE_INVOKING = '1'
    Invoke-Msys 'pacman -Sy --noconfirm'
    foreach ($pkg in $MsysPackages) {
        & (Join-Path $Msys 'usr\bin\bash.exe') -lc "pacman -Q $pkg" *> $null
        if ($LASTEXITCODE -eq 0) {
            Write-Host "    ${pkg}: already installed"
            continue
        }
        Invoke-Msys "pacman -S --noconfirm --needed $pkg"
        $state.msys += $pkg
        Save-State $state
    }
}

# --- recipes -----------------------------------------------------------------

function Import-RecipeSet([string]$source) {
    Step "Importing recipes from $source"
    $work = Join-Path $WinDir 'recipes-import'
    if (Test-Path $work) { Remove-Item -Recurse -Force $work }
    New-Item -ItemType Directory -Force -Path $work | Out-Null
    $dir = $source
    if ($source -match '^https://') {
        $archive = Join-Path $work 'recipes.tar.gz'
        Invoke-WebRequest -Uri $source -OutFile $archive -UseBasicParsing
        $source = $archive
    } elseif ($source -match '^http://') {
        throw "refusing plain-http recipe download: $source"
    }
    if (-not (Test-Path $source -PathType Container)) {
        $hash = (Get-FileHash -Algorithm SHA256 $source).Hash.ToLowerInvariant()
        if ($RecipesSha256) {
            if ($hash -ne $RecipesSha256.ToLowerInvariant()) { throw "recipes archive sha256 $hash, expected $RecipesSha256" }
        } else {
            Write-Host "    note: -RecipesSha256 not given; archive sha256 is $hash"
        }
        $dir = Join-Path $work 'unpacked'
        New-Item -ItemType Directory -Force -Path $dir | Out-Null
        & tar -xf $source -C $dir
        if ($LASTEXITCODE -ne 0) { throw 'unpacking the recipes failed' }
    }
    & go run ./tools/recipes import $dir
    if ($LASTEXITCODE -ne 0) { throw 'importing the recipes failed' }
    Remove-Item -Recurse -Force $work
}

# --- build -------------------------------------------------------------------

# git's output, or $null if it fails or isn't there. (Windows PowerShell
# turns a native command's stderr into a terminating error under 'Stop'.)
function Invoke-GitQuiet {
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $out = & git @args 2>$null
        if ($LASTEXITCODE -eq 0 -and $out) { return "$out".Trim() }
    } catch {
    } finally {
        $ErrorActionPreference = $prev
    }
    return $null
}

# The version, as scripts/version.sh works it out: $env:WHEELHOUSE_VERSION,
# .version, the tag GitHub Actions is building, git describe, else
# 0.0.0-dev+<commit>; without the "v".
function Get-Version {
    $v = $env:WHEELHOUSE_VERSION
    $file = Join-Path $Root '.version'
    if (-not $v -and (Test-Path $file)) { $v = (Get-Content -Raw $file).Trim() }
    if (-not $v -and $env:GITHUB_REF_TYPE -eq 'tag') { $v = $env:GITHUB_REF_NAME }
    if (-not $v) { $v = Invoke-GitQuiet describe --tags --match 'v[0-9]*' --dirty }
    if (-not $v) {
        $sha = Invoke-GitQuiet rev-parse --short HEAD
        if (-not $sha) { $sha = 'unknown' }
        $v = "0.0.0-dev+$sha"
    }
    $v = "$v".Trim() -replace '^v', ''
    if ($v -notmatch '^[0-9][A-Za-z0-9.+~-]{0,30}[A-Za-z0-9]$') { throw "'$v' is not a usable version (want e.g. v1.2.3 tags)" }
    return $v
}

function Invoke-Go {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "go $($args -join ' ') failed ($LASTEXITCODE)" }
}

function Build-Exes {
    Step 'Building wheelhouse.exe (the app) and wheelhouse-cli.exe'
    $env:Path = "$Ucrt;$env:Path"
    $env:CGO_ENABLED = '1'
    $env:CC = 'gcc'
    $pkgconfig = Join-Path $Ucrt 'pkg-config.exe'
    if (-not (Test-Path $pkgconfig)) { $pkgconfig = Join-Path $Ucrt 'pkgconf.exe' }
    $env:PKG_CONFIG = $pkgconfig
    $env:GOCACHE = Join-Path $Cache 'go-build'
    $env:GOMODCACHE = Join-Path $Cache 'go-mod'
    $env:GOFLAGS = '-buildvcs=false -modcacherw'
    $env:GOTOOLCHAIN = 'local'
    New-Item -ItemType Directory -Force -Path $Dist | Out-Null
    Get-ChildItem -Path $Dist -Filter '*.dll' -ErrorAction SilentlyContinue | Remove-Item -Force

    # One file each: libusb and the GCC runtime are linked in (MSYS2 ships
    # libusb-1.0.a), so nothing has to sit beside the exe.
    $ldflags = "-X github.com/d3vil-st/ipod-classic-wheelhouse/internal/version.Version=$Version -linkmode=external -extldflags=-static"
    # The manifest, icon and version information (tools\winres), per exe:
    # the app asks for administrator rights, the command line doesn't.
    $syso = Join-Path $Root 'cmd\wheelhouse\rsrc_windows_amd64.syso'
    $gui = Join-Path $Dist 'wheelhouse.exe'
    $cli = Join-Path $Dist 'wheelhouse-cli.exe'
    try {
        Invoke-Go run ./tools/winres -o $syso -version $Version -gui -name wheelhouse.exe
        Invoke-Go build -tags wingui -trimpath -ldflags "$ldflags -H=windowsgui" -o $gui ./cmd/wheelhouse
        Invoke-Go run ./tools/winres -o $syso -version $Version -name wheelhouse-cli.exe
        Invoke-Go build -trimpath -ldflags $ldflags -o $cli ./cmd/wheelhouse
    } finally {
        Remove-Item -Force -ErrorAction SilentlyContinue $syso
    }

    # Nothing from MinGW may be left to load at run time.
    $objdump = Join-Path $Ucrt 'objdump.exe'
    foreach ($exe in @($gui, $cli)) {
        $dlls = @(& $objdump -p $exe | Select-String 'DLL Name:\s*(\S+)' | ForEach-Object { $_.Matches[0].Groups[1].Value })
        $mingw = @($dlls | Where-Object { Test-Path (Join-Path $Ucrt $_) })
        if ($mingw.Count -gt 0) { throw "$exe needs $($mingw -join ', ') beside it: it must be linked statically" }
        Write-Host "    $exe ($([math]::Round((Get-Item $exe).Length / 1MB)) MB), imports only $($dlls -join ', ')"
    }

    # `version` prints the version, then the embedded recipes (the command
    # line's; the app is the same build with its window).
    $lines = @(& $cli version)
    if ($LASTEXITCODE -ne 0) { throw "wheelhouse-cli.exe does not start ($LASTEXITCODE)" }
    $got = "$($lines[0])".Trim()
    if ($got -ne "wheelhouse $Version") { throw "wheelhouse-cli.exe version says '$got', not 'wheelhouse $Version'" }
    if ($lines.Count -gt 1) { Write-Host "    $($lines[1])" }
    if ($env:GITHUB_REF -like 'refs/tags/v*' -and -not ("$($lines[1])" -match '^recipes: [1-9]')) {
        throw 'wheelhouse-cli.exe embeds no recipes: a release must'
    }
}

# --- main --------------------------------------------------------------------

Push-Location $Root
try {
    if (-not $SkipInstall) { Install-Environment }
    Update-Path

    Step 'Checking the bluewheel and freeboot submodules (embedded firmware pins, Disk Mode patch)'
    if (-not (Test-Path 'third_party\bluewheel\firmware\2.0.4\firmware.json') -or
        -not (Test-Path 'third_party\freeboot\tools\flsh_patch\disk_lba48.json')) {
        & git submodule update --init third_party/bluewheel third_party/freeboot
        if ($LASTEXITCODE -ne 0) { throw 'git submodule update failed (are bluewheel and freeboot pushed?)' }
    }

    $Version = Get-Version
    Write-Host "==> Version $Version" -ForegroundColor Cyan

    if ($Recipes) { Import-RecipeSet $Recipes }
    if (-not (Test-Path 'assets\payloads\recipes\recipes.tar.zst')) {
        Write-Warning 'no recipes embedded: the app will have nothing to install (use -Recipes).'
    }
    if (-not (Test-Path 'assets\payloads\install.dfu')) {
        Write-Warning 'no bootloader installer embedded (assets\payloads\install.dfu, built by scripts/installer.sh on Linux): the app will refuse to install.'
    }

    Build-Exes
    Step 'Done'
} finally {
    Pop-Location
}
