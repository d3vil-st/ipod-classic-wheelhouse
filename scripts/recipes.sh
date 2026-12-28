#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Fill assets/payloads/recipes (embedded by `go build`, never committed).
#
#   scripts/recipes.sh fetch <dir | file.tar.gz | https://…/recipes.tar.gz>
#       Import a recipe artifact (bluewheel --emit-recipe output, e.g. from CI).
#       RECIPES_SHA256=<hex> checks an archive or download before unpacking.
#
#   scripts/recipes.sh local [fw/features[+variant...] ...]
#       (default: the plugins' bases of the Classic's firmwares, each
#       recipe with every plugin, with the +demo variants; RECIPES_VIDEO=1
#       adds every feature set with sysinfo, which wheelhouse always
#       installs, of a firmware with no base (1.3, for a -tags video
#       build) --
#       build.py --list-sets; variants: demo, debug, btlog, high,
#       build.py's flags). RECIPE_JOBS=<n> builds n at a time (default: nproc).
#       The default set is rebuilt only when bluewheel's build version
#       (build.py --version) differs from the staged recipes';
#       FORCE_RECIPES=1 rebuilds anyway. A release bluewheel builds them
#       without the firmware, as CI does, pinned by its committed goldens
#       (its release checked every set builds so): half the time and a
#       sixth of the memory of building every bundle. RECIPES_WITH_FIRMWARE=1
#       builds the bundles and computes the goldens here, as a development
#       bluewheel (RECIPES_ALLOW_DEV_BLUEWHEEL=1) always does; it needs the
#       inputs. RECIPES_WITHOUT_FIRMWARE=1 forces the CI mode.
#       The bluewheel checkout must be exactly at a release tag (below).
#       Build the recipes with bluewheel from your own Apple inputs, then
#       import them. BLUEWHEEL=<checkout> (default third_party/bluewheel),
#       BLUEWHEEL_INPUTS=<dir> (a dir of inputs or of per-firmware input dirs,
#       each passed as --inputs; default: bluewheel's own inputs/),
#       needs python3 and bluewheel's ARM toolchain.
#
#   scripts/recipes.sh check
#       Check BLUEWHEEL (default third_party/bluewheel) is at a release tag.
#
# Either way tools/recipes validates every recipe (blob hashes, all four
# pins, a bluewheel release), copies only recipe.json and the blobs it names
# into its staging tree (build/recipes), and packs that into the embedded
# archive.
#
# wheelhouse pins bluewheel only at release tags (vMAJOR.MINOR.PATCH, made
# by bluewheel's release.py, the only commits with goldens for their own
# version): `local` refuses a checkout that isn't exactly at one (or has
# uncommitted changes to its build inputs), and the import refuses recipes
# from a development build ("v0.2.1+dev-1a2b3c4", told by its "+dev-"
# marker). For local development only, RECIPES_ALLOW_DEV_BLUEWHEEL=1 takes
# a development build anyway; it is refused where CI is set (CI never
# embeds one).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

work=$(mktemp -d "${TMPDIR:-/tmp}/wheelhouse-recipes.XXXXXX")
cleanup() { if [ -n "${work:-}" ] && [ -d "$work" ]; then rm -rf -- "$work"; fi; }
trap cleanup EXIT

# RECIPES_ALLOW_DEV_BLUEWHEEL=1: local development only, never in CI.
allow_dev() {
	[ -n "${RECIPES_ALLOW_DEV_BLUEWHEEL:-}" ] || return 1
	if [ -n "${CI:-}" ]; then
		echo "RECIPES_ALLOW_DEV_BLUEWHEEL is for local development: CI embeds bluewheel releases only" >&2
		exit 1
	fi
	return 0
}

import() {
	if allow_dev; then
		go run ./tools/recipes import -allow-dev "$@"
	else
		go run ./tools/recipes import "$@"
	fi
}

# check_release <bluewheel checkout>: HEAD carries a release tag and
# build.py --version is that tag (so no uncommitted change to the inputs).
check_release() {
	local bw=$1 head tags version
	if [ ! -f "$bw/build.py" ]; then
		echo "no bluewheel at $bw (git submodule update --init third_party/bluewheel, or BLUEWHEEL=<checkout>)" >&2
		exit 1
	fi
	head=$(git -C "$bw" rev-parse --short=7 HEAD 2>/dev/null || echo unknown)
	tags=$(git -C "$bw" tag --points-at HEAD 2>/dev/null | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true)
	version=$(python3 "$bw/build.py" --version)
	if [ -n "$tags" ] && printf '%s\n' "$tags" | grep -qxF -- "$version"; then
		echo "bluewheel $version: a release"
		return
	fi
	case $version in
	v*+dev-*)
		if allow_dev; then
			echo "warning: bluewheel $version at $bw is a development build" \
				"(RECIPES_ALLOW_DEV_BLUEWHEEL=1): for local use only, never to ship" >&2
			return
		fi
		;;
	esac
	cat >&2 <<EOF
$bw is not at a bluewheel release: HEAD $head, version $version${tags:+ (tagged $tags, with uncommitted changes to its build inputs)}.
wheelhouse pins bluewheel only at release tags (vMAJOR.MINOR.PATCH, made with
bluewheel's release.py). Move it to one:
    git -C $bw fetch --tags && git -C $bw checkout vMAJOR.MINOR.PATCH
(the submodule: then git add third_party/bluewheel and commit). For local
development only: RECIPES_ALLOW_DEV_BLUEWHEEL=1.
EOF
	exit 1
}

verify_sha256() {
	local file=$1
	if [ -n "${RECIPES_SHA256:-}" ]; then
		echo "${RECIPES_SHA256}  ${file}" | sha256sum -c --quiet -
	else
		echo "note: RECIPES_SHA256 not set; archive sha256 is $(sha256sum "$file" | cut -d' ' -f1)" >&2
	fi
}

fetch() {
	local src=${1:?usage: recipes.sh fetch <dir | file.tar.gz | https URL>}
	case "$src" in
	https://*)
		echo "downloading $src"
		curl -fsSL --proto '=https' -o "$work/recipes.tar.gz" "$src"
		src="$work/recipes.tar.gz"
		;;
	http://*)
		echo "refusing plain-http recipe download: $src" >&2
		exit 1
		;;
	esac
	if [ -d "$src" ]; then
		import "$src"
		return
	fi
	verify_sha256 "$src"
	mkdir "$work/unpacked"
	tar -xf "$src" -C "$work/unpacked" --no-same-owner --no-same-permissions
	import "$work/unpacked"
}

local_build() {
	local bw=${BLUEWHEEL:-third_party/bluewheel}
	if [ ! -f "$bw/build.py" ]; then
		echo "no bluewheel at $bw (git submodule update --init third_party/bluewheel, or BLUEWHEEL=<checkout>)" >&2
		exit 1
	fi
	if ! grep -q -- '--list-sets' "$bw/build.py"; then
		echo "$bw/build.py has no feature sets (--list-sets); update the bluewheel checkout" >&2
		exit 1
	fi
	check_release "$bw"
	local targets=("$@") replace=()
	if [ ${#targets[@]} -eq 0 ]; then
		# Every valid feature set on every firmware bluewheel lists (the
		# Classic's and the iPod with video's 1.3), with the +demo variants:
		# the whole set the installer offers, replacing what was staged
		# before.
		# Where a firmware has sysinfo, every set carries it: wheelhouse
		# always installs it (the iPod then names its build, for the
		# post-install check and the next run's update check). A firmware
		# without it (1.3 before bluewheel's 1.3 sysinfo): all of its sets.
		# A firmware with the plugins' base (<fw>/base, base+lba48 on 1.1.2 and 2.0.1:
		# the Classic's) gets its bases alone: their recipes list every
		# plugin, and wheelhouse installs every combination of features as
		# plugins of a base. Another (the iPod with video's 1.3) its feature
		# sets.
		# A firmware with no base only with RECIPES_VIDEO=1 (a build with
		# -tags video: device.VideoSupport).
		mapfile -t targets < <(python3 "$bw/build.py" --list-sets | awk -F/ -v video="${RECIPES_VIDEO:-}" '
			{ line[NR] = $0; fw[NR] = $1
			  if ($0 ~ /(\/|\+)sysinfo(\+|$)/) has[$1] = 1
			  if ($0 ~ /\/base(\+|$)/) base[$1] = 1 }
			END { for (i = 1; i <= NR; i++)
				if (base[fw[i]] ? line[i] ~ /\/base(\+|$)/ :
				    (video != "" && (!has[fw[i]] || line[i] ~ /(\/|\+)sysinfo(\+|$)/))) print line[i] }')
		replace=(-replace)
	fi
	# BLUEWHEEL_INPUTS: a directory of inputs, or of per-firmware input
	# directories (like bluewheel's inputs/); each one is passed as --inputs.
	local inputs=()
	if [ -n "${BLUEWHEEL_INPUTS:-}" ]; then
		inputs=(--inputs "$BLUEWHEEL_INPUTS")
		for sub in "$BLUEWHEEL_INPUTS"/*/; do
			[ -d "$sub" ] && inputs+=(--inputs "$sub")
		done
	fi
	# A full rebuild only when bluewheel's version or commit moved
	# (build.py --version: the release tag, or a development build's commit;
	# each recipe's generator: "bluewheel <commit>", which tells a release
	# redone under the same tag) against the staged recipes'.
	# FORCE_RECIPES=1 rebuilds anyway; a -dirty version always does.
	if [ ${#replace[@]} -gt 0 ] && [ -z "${FORCE_RECIPES:-}" ]; then
		local want have commit
		want=$(python3 "$bw/build.py" --version)
		commit=$(git -C "$bw" rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
		have=$(python3 - "${#targets[@]}" "$want" "bluewheel $commit" <<'PY'
import glob, json, sys
want_count, want, generator = int(sys.argv[1]), sys.argv[2], sys.argv[3]
files = glob.glob("build/recipes/*/*/recipe.json")
recipes = [json.load(open(f)) for f in files]
versions = {r.get("bluewheel_version", "") for r in recipes}
generators = {r.get("generator", "") for r in recipes}
print("current" if len(files) == want_count and versions == {want} and generators == {generator}
      and not want.endswith("-dirty") else "stale")
PY
)
		if [ "$have" = current ]; then
			echo "recipes are up to date (bluewheel $want, ${#targets[@]} recipes); FORCE_RECIPES=1 rebuilds"
			go run ./tools/recipes pack
			return
		fi
	fi
	local jobs=${RECIPE_JOBS:-$(nproc)}
	echo "building ${#targets[@]} recipes with $bw ($jobs at a time)"
	# Without the firmware (a release bluewheel, by default; CI): the goldens
	# come from bluewheel's committed firmware/goldens.json, for exactly the
	# same build, or stay empty and the import refuses the recipe. A
	# development bluewheel has no goldens for its version: with the firmware.
	local mode=--without-firmware
	if [ -z "${RECIPES_WITHOUT_FIRMWARE:-}" ] &&
		{ [ -n "${RECIPES_WITH_FIRMWARE:-}" ] || allow_dev; }; then
		mode="--emit-recipe --recipe-only"
	fi
	if [ "$mode" = --without-firmware ]; then
		inputs=()
	fi
	# At a release, the builds name it (--revision <tag>), as bluewheel's
	# release.py records their goldens: a plugin's debug pages say which build
	# they are, the release's tag there and the commit in a development build,
	# so without it no base recipe would match its goldens.
	local version revision=()
	version=$(python3 "$bw/build.py" --version)
	case $version in
	v*+dev-*) ;;
	v*) revision=(--revision "$version") ;;
	esac
	echo "mode: $mode${revision[*]:+ ${revision[*]}}"
	# Each set's scratch tree (about 1 MB) in RAM and deleted once built
	# (bluewheel v0.7.2's toolkit/cache.py): a full build would otherwise
	# write GBs of it to the disk. One directory per bluewheel checkout.
	if [ -z "${BLUEWHEEL_WORK:-}" ] && [ -d "${XDG_RUNTIME_DIR:-}" ]; then
		BLUEWHEEL_WORK="$XDG_RUNTIME_DIR/bluewheel-work/$(cd "$bw" && pwd -P | sha256sum | cut -c1-12)"
		export BLUEWHEEL_WORK
	fi
	export BLUEWHEEL_CLEAN_WORK=${BLUEWHEEL_CLEAN_WORK:-1}
	export BW=$bw WORK=$work MODE="$mode${revision[*]:+ ${revision[*]}}"
	export INPUTS="${inputs[*]}"
	if grep -q -- '"--sets"' "$bw/build.py"; then
		# bluewheel's batch builder (v0.7.2): long-lived workers, each
		# loading the toolkit, the inputs and the caches once, not per set.
		printf '%s\n' "${targets[@]}" >"$work/sets.txt"
		# shellcheck disable=SC2086
		if ! python3 "$bw/build.py" --sets "$work/sets.txt" --jobs "$jobs" $mode "${revision[@]}" \
			--out "$work/build" "${inputs[@]}"; then
			echo "FAILED: bluewheel's batch build" >&2
			exit 1
		fi
		import "${replace[@]}" "$work/build"
		return
	fi
	printf '%s\n' "${targets[@]}" | xargs -P "$jobs" -I{} bash -c '
		target=$1 fw=${1%%/*} spec=${1#*/}
		# features[+variant...]: variants are build.py flags (demo, debug,
		# btlog, high); the output is named as build.py names it.
		flags=() features=()
		for tok in ${spec//+/ }; do
			case "$tok" in
			high | debug | demo) flags+=(--$tok) ;;
			btlog) flags+=(--bt-log) ;;
			*) features+=("$tok") ;;
			esac
		done
		base=$(IFS=+; echo "${features[*]}")
		log="$WORK/log-${fw}-${spec}.log"
		# shellcheck disable=SC2086
		# shellcheck disable=SC2086
		if ! python3 "$BW/build.py" "${base:-core}" --fw "$fw" "${flags[@]}" $MODE \
			--out "$WORK/build" $INPUTS >"$log" 2>&1; then
			echo "FAILED $target" >&2
			cat "$log" >&2
			exit 255
		fi
		echo "built $target"
	' _ {}
	import "${replace[@]}" "$work/build"
}

cmd=${1:-}
shift || true
case "$cmd" in
fetch) fetch "$@" ;;
local) local_build "$@" ;;
check) check_release "${BLUEWHEEL:-third_party/bluewheel}" ;;
*)
	sed -n '4,41p' "$0" >&2
	exit 2
	;;
esac
