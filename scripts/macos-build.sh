#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Build wheelhouse for macOS, on a Mac: the Go core and the SwiftUI app
# around it, as dist/macos/Wheelhouse.app and dist/wheelhouse-macos-<arch>.dmg
# (the app and a link to Applications, to drag it into).
#
#   scripts/macos-build.sh [--core-only]
#
# Needs Xcode's command-line tools (xcode-select --install) and Homebrew;
# installs what is missing of go, libusb and pkg-config with brew.
#
# Recipes: the archive this build embeds, assets/payloads/recipes/
# recipes.tar.zst, is never committed. Copy it from where you built it
# (scripts/recipes.sh local), or set RECIPES=<dir|.tar.gz|https URL>
# [RECIPES_SHA256=hex] to import an artifact first.
#
# The bootloader installer, assets/payloads/install.dfu, is never committed
# either: scripts/installer.sh builds it (it needs the ARM toolchain), or
# copy it from where you built it. The build refuses one that isn't the
# pinned build.
#
# The app is signed ad hoc (enough to run it on the Mac that built it, and
# for Apple Silicon); a copy downloaded elsewhere needs right-click > Open
# once, until it is signed with a Developer ID and notarized.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

core_only=0
[ "${1:-}" = --core-only ] && core_only=1

step() { printf '\033[36m==> %s\033[0m\n' "$*"; }
die() { echo "macos-build: $*" >&2; exit 1; }

[ "$(uname -s)" = Darwin ] || die "this builds the macOS app, on macOS"
arch=$(uname -m)

step "Checking the tools"
command -v brew >/dev/null || die "Homebrew is missing: https://brew.sh"
for pkg in go libusb pkg-config; do
	if brew list --versions "$pkg" >/dev/null; then
		echo "    $pkg: installed"
	else
		echo "    installing $pkg"
		brew install "$pkg"
	fi
done
if [ $core_only = 0 ]; then
	command -v swift >/dev/null || die "Swift is missing: xcode-select --install"
fi

step "Checking the bluewheel and freeboot submodules (embedded pins, features, Disk Mode patch)"
if [ ! -f third_party/bluewheel/firmware/features.json ] ||
	[ ! -f third_party/freeboot/tools/flsh_patch/disk_lba48.json ]; then
	git submodule update --init third_party/bluewheel third_party/freeboot
fi

if [ -n "${RECIPES:-}" ]; then
	step "Importing recipes from $RECIPES"
	scripts/recipes.sh fetch "$RECIPES"
fi
if [ ! -f assets/payloads/recipes/recipes.tar.zst ]; then
	echo "warning: no recipes embedded (assets/payloads/recipes/recipes.tar.zst): the app will have nothing to install" >&2
fi
if [ -f assets/payloads/install.dfu ]; then
	scripts/installer.sh check
else
	echo "warning: no bootloader installer embedded (assets/payloads/install.dfu, scripts/installer.sh): the app will refuse to install" >&2
fi

step "Building the Go core"
out=build/macos
rm -rf "$out"
mkdir -p "$out"
version=$(scripts/version.sh)
CGO_ENABLED=1 GOFLAGS=-buildvcs=false go build -trimpath \
	-ldflags "-X github.com/d3vil-st/ipod-classic-wheelhouse/internal/version.Version=$version" \
	-o "$out/wheelhouse" ./cmd/wheelhouse
"$out/wheelhouse" help >/dev/null
echo "    $out/wheelhouse"
if [ $core_only = 1 ]; then
	step "Done (core only)"
	exit 0
fi

step "Building the app"
pkg=gui/macos/Wheelhouse
swift build -c release --package-path "$pkg"
bin=$(swift build -c release --package-path "$pkg" --show-bin-path)/Wheelhouse

app=dist/macos/Wheelhouse.app
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Helpers" "$app/Contents/Frameworks" "$app/Contents/Resources"
cp "$bin" "$app/Contents/MacOS/Wheelhouse"
cp "$out/wheelhouse" "$app/Contents/Helpers/wheelhouse"

# libusb goes inside the app: the core loads it from Contents/Frameworks.
core="$app/Contents/Helpers/wheelhouse"
libusb=$(otool -L "$core" | awk '/libusb/ {print $1; exit}')
[ -n "$libusb" ] || die "the core doesn't link libusb?"
name=$(basename "$libusb")
cp -L "$libusb" "$app/Contents/Frameworks/$name"
chmod u+w "$app/Contents/Frameworks/$name"
install_name_tool -id "@executable_path/../Frameworks/$name" "$app/Contents/Frameworks/$name"
install_name_tool -change "$libusb" "@executable_path/../Frameworks/$name" "$core"

cat >"$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key><string>io.github.d3vil_st.wheelhouse</string>
	<key>CFBundleName</key><string>WheelHouse</string>
	<key>CFBundleDisplayName</key><string>WheelHouse</string>
	<key>CFBundleExecutable</key><string>Wheelhouse</string>
	<key>CFBundleIconFile</key><string>AppIcon</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>${version}</string>
	<key>CFBundleVersion</key><string>${version}</string>
	<key>LSMinimumSystemVersion</key><string>13.0</string>
	<key>LSApplicationCategoryType</key><string>public.app-category.utilities</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>NSHumanReadableCopyright</key><string>GPL-3.0-or-later</string>
</dict>
</plist>
EOF

step "Copying the license texts"
cp LICENSE "$app/Contents/Resources/"
cp -R licenses "$app/Contents/Resources/"

step "Making the icon"
icon_tmp=$(mktemp -d)
trap 'rm -rf "$icon_tmp"' EXIT
qlmanage -t -s 1024 -o "$icon_tmp" packaging/macos/AppIcon.svg >/dev/null 2>&1 || true
png="$icon_tmp/AppIcon.svg.png"
if [ -f "$png" ]; then
	set_dir="$icon_tmp/AppIcon.iconset"
	mkdir "$set_dir"
	for size in 16 32 128 256 512; do
		sips -z $size $size "$png" --out "$set_dir/icon_${size}x${size}.png" >/dev/null
		sips -z $((size * 2)) $((size * 2)) "$png" --out "$set_dir/icon_${size}x${size}@2x.png" >/dev/null
	done
	iconutil -c icns "$set_dir" -o "$app/Contents/Resources/AppIcon.icns"
else
	echo "    (qlmanage couldn't render the SVG; the app gets the default icon)"
fi

step "Signing (ad hoc)"
codesign --force --sign - "$app/Contents/Frameworks/$name"
codesign --force --sign - "$core"
codesign --force --sign - "$app"
codesign --verify --deep "$app"

step "Making the disk image"
dmg=dist/wheelhouse-macos-$arch.dmg
stage=$(mktemp -d)
trap 'rm -rf "$icon_tmp" "$stage"' EXIT
ditto "$app" "$stage/Wheelhouse.app"
ln -s /Applications "$stage/Applications"
rm -f "$dmg"
hdiutil create -volname WheelHouse -srcfolder "$stage" -fs HFS+ -format UDZO -ov "$dmg" >/dev/null
step "Done"
echo "    app: $app"
echo "    dmg: $dmg"
