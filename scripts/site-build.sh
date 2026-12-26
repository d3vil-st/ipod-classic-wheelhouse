#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Assemble the homepage (site/) into dist/site, for GitHub Pages or a local
# preview:
#
#   scripts/site-build.sh [--version vX.Y.Z] [--shots DIR] [--serve]
#
# --version: the release the download links point at (default: the newest
#   v* tag).
# --shots: the screenshots, as DIR/<linux|windows|macos>/<page>-<scheme>.png
#   (default: site/img, if there). A platform without them has no tab.
# --serve: then serve dist/site on http://127.0.0.1:8000/.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"
REPO=https://github.com/d3vil-st/ipod-classic-wheelhouse
PAGES=d3vil-st.github.io/ipod-classic-wheelhouse
OUT=dist/site

version="" shots="" serve=""
while [ $# -gt 0 ]; do
	case $1 in
	--version) version=$2; shift 2 ;;
	--shots) shots=$2; shift 2 ;;
	--serve) serve=1; shift ;;
	*) echo "site-build: unknown argument $1" >&2; exit 2 ;;
	esac
done
[ -n "$version" ] || version=$(git describe --tags --abbrev=0 --match 'v[0-9]*')
[ -n "$shots" ] || { [ -d site/img ] && shots=site/img || true; }

rm -rf "$OUT"
mkdir -p "$OUT"
cp site/index.html site/style.css site/site.js "$OUT/"
cp packaging/linux/io.github.d3vil_st.wheelhouse.svg "$OUT/icon.svg"
# Try it: the app's own page (wheelhouse web) with its pretend iPod.
mkdir -p "$OUT/try"
cp internal/web/assets/* "$OUT/try/"
platforms=""
if [ -n "$shots" ]; then
	mkdir -p "$OUT/img"
	for p in linux windows macos; do
		if [ -f "$shots/$p/welcome-light.png" ]; then
			cp -r "$shots/$p" "$OUT/img/"
			platforms="$platforms $p"
			# A platform with light shots only (Windows: Win32 has no dark
			# style) shows them in dark mode too.
			for light in "$OUT/img/$p"/*-light.png; do
				dark=${light%-light.png}-dark.png
				[ -f "$dark" ] || cp "$light" "$dark"
			done
		fi
	done
fi
platforms=${platforms# }
# On the iPod: the README's screen grabs, taken over Screen Sharing.
mkdir -p "$OUT/img/ipod"
cp docs/screenshots/*.png "$OUT/img/ipod/"
sed -i -e "s|@VERSION@|$version|g" -e "s|@VERSION_NUM@|${version#v}|g" \
	-e "s|@REPO@|$REPO|g" -e "s|@PAGES@|$PAGES|g" -e "s|@PLATFORMS@|$platforms|g" "$OUT/index.html"
if grep -o '@[A-Z_]*@' "$OUT/index.html"; then
	echo "site-build: placeholders left in index.html" >&2
	exit 1
fi
# Pages serves the files as they are (no Jekyll).
touch "$OUT/.nojekyll"
echo "site-build: $OUT ($version; screenshots: ${platforms:-none})"

if [ -n "$serve" ]; then
	exec python3 -m http.server --bind 127.0.0.1 --directory "$OUT" 8000
fi
