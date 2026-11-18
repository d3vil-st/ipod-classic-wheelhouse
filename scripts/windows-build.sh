#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Cross-build wheelhouse for Windows in a container, for development:
# dist/windows/wheelhouse.exe (the Win32 app) and wheelhouse-cli.exe, plus
# the MinGW DLLs they import (libusb-1.0.dll and the GCC runtime): Fedora's
# MinGW libusb has no static library. Releases are built on Windows by
# scripts/windows-build.ps1 (CI), with libusb linked in: one file each.
#
#   scripts/windows-build.sh
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
RUNTIME=${CONTAINER:-docker}
. /etc/os-release
FEDORA=${FEDORA:-${VERSION_ID:-45}}
IMAGE=wheelhouse-win-build:fc$FEDORA
CACHE=${XDG_CACHE_HOME:-$HOME/.cache}/wheelhouse-win-build
mkdir -p "$CACHE/mod" "$CACHE/build" "$ROOT/dist/windows"
VERSION=$("$ROOT/scripts/version.sh")

if ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
	echo "building the $IMAGE image (once)"
	"$RUNTIME" build -t "$IMAGE" --build-arg FEDORA="$FEDORA" "$ROOT/build/windows"
fi

exec "$RUNTIME" run --rm \
	--user "$(id -u):$(id -g)" \
	-e HOME=/tmp -e GOMODCACHE=/cache/mod -e GOCACHE=/cache/build \
	-e VERSION="$VERSION" \
	-e LDFLAGS="-X github.com/d3vil-st/ipod-classic-wheelhouse/internal/version.Version=$VERSION" \
	-v "$ROOT:/src:z" -v "$CACHE:/cache:z" \
	"$IMAGE" sh -euc '
		# The manifest, icon and version information (built for this host).
		res() { GOOS= GOARCH= CGO_ENABLED=0 go run ./tools/winres -o cmd/wheelhouse/rsrc_windows_amd64.syso "$@"; }
		trap "rm -f cmd/wheelhouse/rsrc_windows_amd64.syso" EXIT
		res -version "$VERSION" -gui -name wheelhouse.exe
		go build -tags wingui -trimpath -ldflags "$LDFLAGS -H=windowsgui" -o dist/windows/wheelhouse.exe ./cmd/wheelhouse
		res -version "$VERSION" -name wheelhouse-cli.exe
		go build -trimpath -ldflags "$LDFLAGS" -o dist/windows/wheelhouse-cli.exe ./cmd/wheelhouse
		sysroot=/usr/x86_64-w64-mingw32/sys-root/mingw/bin
		# Copy the MinGW DLLs the exes (and libusb) import.
		for dll in $(x86_64-w64-mingw32-objdump -p dist/windows/wheelhouse.exe "$sysroot/libusb-1.0.dll" |
			sed -n "s/.*DLL Name: //p" | sort -u); do
			[ -f "$sysroot/$dll" ] && cp "$sysroot/$dll" dist/windows/ || true
		done
		ls -l dist/windows
	'
