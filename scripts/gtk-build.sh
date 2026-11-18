#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Build wheelhouse with its GTK4 + libadwaita front end inside a container,
# so the GTK/libadwaita/libusb development packages never touch the host.
#
#   scripts/gtk-build.sh [go build args...]     (default: -o wheelhouse ./cmd/wheelhouse)
#   scripts/gtk-build.sh go <go subcommand...>  (e.g. go get ..., go vet ...)
#
# The image is the host's Fedora release (from /etc/os-release), so the
# binary runs against the host's own GTK and libadwaita. Go's module and
# build caches persist in ~/.cache/wheelhouse-gtk-build. CONTAINER=podman
# to use podman instead of docker.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
RUNTIME=${CONTAINER:-docker}
. /etc/os-release
if [ "${ID:-}" != fedora ]; then
	echo "gtk-build: the image is Fedora-based; on ${ID:-this system} set FEDORA=<release> and" \
		"make sure the host's GTK/libadwaita are at least as new" >&2
fi
FEDORA=${FEDORA:-${VERSION_ID:-45}}
IMAGE=wheelhouse-gtk-build:fc$FEDORA
CACHE=${XDG_CACHE_HOME:-$HOME/.cache}/wheelhouse-gtk-build
mkdir -p "$CACHE/mod" "$CACHE/build"

if ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
	echo "building the $IMAGE image (once)"
	"$RUNTIME" build -t "$IMAGE" --build-arg FEDORA="$FEDORA" "$ROOT/build/gtk"
fi

if [ "${1:-}" = go ]; then
	shift
	cmd=(go "$@")
else
	[ $# -gt 0 ] || set -- -o wheelhouse ./cmd/wheelhouse
	cmd=(go build -tags gtk "$@")
fi

# :z relabels the mounts for SELinux (shared label; the host keeps access).
exec "$RUNTIME" run --rm \
	--user "$(id -u):$(id -g)" \
	-e HOME=/tmp -e GOMODCACHE=/cache/mod -e GOCACHE=/cache/build \
	-v "$ROOT:/src:z" -v "$CACHE:/cache:z" \
	"$IMAGE" "${cmd[@]}"
