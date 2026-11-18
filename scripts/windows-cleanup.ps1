# SPDX-License-Identifier: GPL-3.0-or-later
<#
.SYNOPSIS
    Clean up after scripts\windows-build.ps1.

.DESCRIPTION
    By default removes the build outputs (dist\windows: wheelhouse.exe and
    wheelhouse-cli.exe) and the build caches (build\windows\cache: Go's;
    and, from builds before the Win32 app, the WinUI project's bin\ and
    obj\ and NuGet's cache). With -Tools it also uninstalls what windows-build.ps1
    installed -- only that, as recorded in build\windows\state.json: winget
    packages it added and MSYS2 packages it added to an MSYS2 you already
    had. Tools you had before are never touched.

    Every step supports -WhatIf (show what would go) and -Confirm.

.PARAMETER Tools
    Also uninstall the tools windows-build.ps1 installed.

.PARAMETER KeepOutput
    Keep dist\ (the built exes); remove only caches and intermediates.

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File scripts\windows-cleanup.ps1 -Tools -WhatIf
#>
[CmdletBinding(SupportsShouldProcess = $true)]
param(
    [switch]$Tools,
    [switch]$KeepOutput
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$Root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$WinDir = Join-Path $Root 'build\windows'
$StateFile = Join-Path $WinDir 'state.json'
$Msys = 'C:\msys64'

function Remove-Path {
    [CmdletBinding(SupportsShouldProcess = $true)]
    param([string]$path)
    if (-not (Test-Path $path)) { return }
    if ($PSCmdlet.ShouldProcess($path, 'Remove')) {
        Remove-Item -Recurse -Force $path
        Write-Host "    removed $path"
    }
}

Write-Host '==> Build outputs and caches' -ForegroundColor Cyan
Remove-Path (Join-Path $WinDir 'cache')
Remove-Path (Join-Path $WinDir 'recipes-import')
Remove-Path (Join-Path $Root 'gui\windows\Wheelhouse\bin')
Remove-Path (Join-Path $Root 'gui\windows\Wheelhouse\obj')
if (-not $KeepOutput) {
    Remove-Path (Join-Path $Root 'dist\windows')
    Remove-Path (Join-Path $Root 'dist\wheelhouse-windows-x64.exe') # the WinUI app's, earlier
    Remove-Path (Join-Path $Root 'dist\wheelhouse-windows-x64.zip')
}

if ($Tools) {
    Write-Host '==> Tools windows-build.ps1 installed' -ForegroundColor Cyan
    if (-not (Test-Path $StateFile)) {
        Write-Host '    nothing recorded (build\windows\state.json is missing)'
    } else {
        $state = Get-Content $StateFile -Raw | ConvertFrom-Json
        $msysInstalledByUs = @($state.winget) -contains 'MSYS2.MSYS2'
        # MSYS2 packages: only when MSYS2 itself stays (uninstalling MSYS2
        # removes them anyway).
        if (-not $msysInstalledByUs) {
            foreach ($pkg in @($state.msys)) {
                if ($pkg -and $PSCmdlet.ShouldProcess("MSYS2 package $pkg", 'Uninstall')) {
                    & (Join-Path $Msys 'usr\bin\bash.exe') -lc "pacman -Rns --noconfirm $pkg"
                    if ($LASTEXITCODE -ne 0) { Write-Warning "pacman -Rns $pkg failed ($LASTEXITCODE)" }
                }
            }
        }
        foreach ($id in @($state.winget)) {
            if ($id -and $PSCmdlet.ShouldProcess($id, 'winget uninstall')) {
                & winget uninstall --exact --id $id --silent --disable-interactivity
                if ($LASTEXITCODE -ne 0) { Write-Warning "winget uninstall $id failed ($LASTEXITCODE)" }
            }
        }
        if ($PSCmdlet.ShouldProcess($StateFile, 'Remove')) {
            Remove-Item -Force $StateFile
        }
    }
}

Write-Host '==> Done' -ForegroundColor Cyan
