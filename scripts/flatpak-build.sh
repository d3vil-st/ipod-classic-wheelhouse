#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Build the Flatpak (GNOME runtime) from the working tree, embedded recipes
# included, and bundle it as dist/wheelhouse.flatpak:
#
#   scripts/flatpak-build.sh          # build + bundle
#   flatpak install --user dist/wheelhouse.flatpak
#
# Uses the host's flatpak-builder if there is one, else Flathub's
# org.flatpak.Builder (installed per user). The GNOME SDK/runtime and the
# Go extension come from Flathub (--install-deps-from); they need ~4 GB.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
APP=io.github.d3vil_st.wheelhouse
MANIFEST=packaging/flatpak/$APP.yml

# Everything goes into the per-user installation, which needs its own remote.
flatpak remote-add --user --if-not-exists flathub https://dl.flathub.org/repo/flathub.flatpakrepo

if command -v flatpak-builder >/dev/null 2>&1; then
	FB=(flatpak-builder)
else
	flatpak info --user org.flatpak.Builder >/dev/null 2>&1 ||
		flatpak install --user -y --noninteractive flathub org.flatpak.Builder
	FB=(flatpak run org.flatpak.Builder)
fi

# GOPROXY=<value> overrides the module proxy for this build (e.g. "direct"
# when the default proxy's downloads fail on this network): a copy of the
# manifest with it set in the module's build environment.
if [ -n "${GOPROXY:-}" ]; then
	mkdir -p build-flatpak
	# (one directory less deep than the original: the source path follows)
	sed -e "s|^\(        GOPATH: .*\)\$|\1\n        GOPROXY: $GOPROXY|" \
		-e "s|^\(        path: \)\.\./\.\.\$|\1..|" "$MANIFEST" >"build-flatpak/$APP.yml"
	MANIFEST=build-flatpak/$APP.yml
fi

"${FB[@]}" --user --install-deps-from=flathub --force-clean --ccache \
	--repo=build-flatpak/repo build-flatpak/build "$MANIFEST"
mkdir -p dist
flatpak build-bundle build-flatpak/repo dist/wheelhouse.flatpak "$APP" \
	--runtime-repo=https://dl.flathub.org/repo/flathub.flatpakrepo
echo "dist/wheelhouse.flatpak: flatpak install --user dist/wheelhouse.flatpak"
