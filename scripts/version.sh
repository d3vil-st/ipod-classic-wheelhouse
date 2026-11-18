#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Print wheelhouse's version, without the "v": the first of
#   $WHEELHOUSE_VERSION
#   .version at the top of the tree (CI writes it, for builds in a sandbox
#     that has no git: the snap and the Flatpak)
#   the tag GitHub Actions is building ($GITHUB_REF_TYPE=tag)
#   git describe --tags (e.g. 0.2.0, or 0.2.0-3-gabc1234-dirty past it)
#   0.0.0-dev+<commit>
# Every build stamps it: the binaries (internal/version), the snap's
# version, the Flatpak's metainfo release and the Windows app's file version.
set -eu
cd "$(dirname "$0")/.."

v=${WHEELHOUSE_VERSION:-}
if [ -z "$v" ] && [ -s .version ]; then
	v=$(cat .version)
fi
if [ -z "$v" ] && [ "${GITHUB_REF_TYPE:-}" = tag ]; then
	v=$GITHUB_REF_NAME
fi
if [ -z "$v" ]; then
	v=$(git describe --tags --match 'v[0-9]*' --dirty 2>/dev/null || true)
fi
if [ -z "$v" ]; then
	v=0.0.0-dev+$(git rev-parse --short HEAD 2>/dev/null || echo unknown)
fi
v=${v#v}

# What every target accepts (the snap is strictest: 32 characters, these
# characters, starting and ending with a letter or digit).
if ! printf '%s\n' "$v" | grep -Eq '^[0-9][A-Za-z0-9.+~-]{0,30}[A-Za-z0-9]$'; then
	echo "version.sh: '$v' is not a usable version (want e.g. v1.2.3 tags)" >&2
	exit 1
fi
printf '%s\n' "$v"
