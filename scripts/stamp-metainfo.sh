#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Add this build's version to an installed AppStream metainfo file, as its
# newest <release>, unless it is already listed (the Flatpak and the snap
# show the version from there).
#
#   scripts/stamp-metainfo.sh <metainfo.xml> <version>
set -eu
file=$1 v=$2
if grep -q "<release version=\"$v\"" "$file"; then
	exit 0
fi
date=$(date -u +%Y-%m-%d)
sed -i "s|^\([[:space:]]*\)<releases>|&\n\1  <release version=\"$v\" date=\"$date\"/>|" "$file"
grep -q "<release version=\"$v\"" "$file" || { echo "stamp-metainfo: no <releases> in $file" >&2; exit 1; }
