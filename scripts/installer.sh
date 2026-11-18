#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Fill assets/payloads/install.dfu (embedded by `go build`, never committed):
# the bootloader installer, built with freeboot from source.
#
#   scripts/installer.sh
#       Build install.dfu with freeboot (scripts/setup.sh, then
#       scripts/build_inplace.sh there: Rockbox's mks5lboot with freeboot's
#       patcher, no Apple inputs) and put it in assets/payloads.
#       FREEBOOT=<checkout> (default third_party/freeboot: git submodule
#       update --init third_party/freeboot). Its committed HEAD is what is
#       built, in a temporary clone: the checkout is left as it is.
#       ROCKBOX=<checkout> takes Rockbox's pinned commit from a clone you
#       have (default: freeboot's rockbox submodule if it is checked out,
#       else that one commit from Rockbox's repository).
#       Needs git, python3, make, gcc with libusb-1.0's headers (for
#       mks5lboot), and the ARM toolchain: arm-none-eabi-gcc and binutils
#       (or Rockbox's arm-elf-eabi-).
#       Does nothing when assets/payloads/install.dfu is already the pinned
#       build; FORCE_INSTALLER=1 builds anyway.
#
#   scripts/installer.sh check
#       Check assets/payloads/install.dfu is the pinned build.
#
# The pin is InstallDFUPin (internal/device/install_dfu.go): the sha256 of
# the build that was checked on a device. The build is reproducible (Fedora
# 45's arm-none-eabi-gcc 15.2.0, as in CI's installer.yml), so a build with
# another hash is refused and nothing is put in assets/payloads; the
# installer refuses to send one too. Moving the freeboot submodule means a
# new pin: set it to the hash this prints, and check that build on a device.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

OUT=assets/payloads/install.dfu
PIN=$(sed -n 's/^const InstallDFUPin = "\([0-9a-f]\{64\}\)"$/\1/p' internal/device/install_dfu.go)
if [ -z "$PIN" ]; then
	echo "no InstallDFUPin in internal/device/install_dfu.go" >&2
	exit 1
fi

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	else
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

pinned() { [ -f "$1" ] && [ "$(sha256 "$1")" = "$PIN" ]; }

check() {
	if [ ! -f "$OUT" ]; then
		echo "no $OUT (scripts/installer.sh builds it)" >&2
		exit 1
	fi
	if ! pinned "$OUT"; then
		echo "$OUT is not the pinned build: sha256 $(sha256 "$OUT"), not $PIN" >&2
		exit 1
	fi
	echo "$OUT: the pinned build ($PIN)"
}

# real_tool <name>: its path, past ccache's wrappers (which go by the name
# they are called with, so they can't be linked under another).
real_tool() {
	local p
	while IFS= read -r p; do
		case $(readlink -f "$p") in
		*/ccache) ;;
		*)
			printf '%s\n' "$p"
			return
			;;
		esac
	done < <(type -aP "$1" 2>/dev/null)
	return 1
}

build() {
	local fb=${FREEBOOT:-third_party/freeboot}
	if [ -z "${FORCE_INSTALLER:-}" ] && pinned "$OUT"; then
		echo "$OUT is up to date (the pinned build); FORCE_INSTALLER=1 builds anyway"
		return
	fi
	if [ ! -f "$fb/scripts/build_inplace.sh" ]; then
		echo "no freeboot at $fb (git submodule update --init third_party/freeboot, or FREEBOOT=<checkout>)" >&2
		exit 1
	fi
	if grep -q STOCK_BODY "$fb/scripts/setup.sh"; then
		echo "$fb builds its installer from Apple's bootloader (STOCK_BODY): wheelhouse needs" \
			"the self-patching one, freeboot v0.1.0 or later" >&2
		exit 1
	fi
	local prefix gcc
	for prefix in arm-none-eabi- arm-elf-eabi-; do
		gcc=$(real_tool "${prefix}gcc") && break
	done
	if [ -z "${gcc:-}" ]; then
		echo "no ARM toolchain: arm-none-eabi-gcc (Fedora: arm-none-eabi-gcc-cs arm-none-eabi-binutils-cs)" >&2
		exit 1
	fi

	local work
	work=$(mktemp -d "${TMPDIR:-/tmp}/wheelhouse-installer.XXXXXX")
	# shellcheck disable=SC2064
	trap "rm -rf -- '$work'" EXIT

	# freeboot's scripts look for arm-elf-eabi-* in $HOME/bin first. The
	# build gets its own HOME: that directory, and no git configuration of
	# the user's (setup.sh applies a patch with git am).
	mkdir -p "$work/home/bin"
	local tool path
	for tool in gcc cpp as ld ar nm objcopy objdump ranlib strip; do
		path=$(real_tool "$prefix$tool") || continue
		ln -s "$path" "$work/home/bin/arm-elf-eabi-$tool"
	done

	local version
	version=$(git -C "$fb" describe --tags --always 2>/dev/null || echo unknown)
	echo "building install.dfu with freeboot $version ($fb), $("$gcc" --version | sed -n 1p)"

	git clone --quiet --no-local "$fb" "$work/freeboot"
	local rb_sha rb_url rb_src=
	rb_sha=$(git -C "$work/freeboot" ls-tree HEAD rockbox | awk '{print $3}')
	rb_url=$(git -C "$work/freeboot" config -f .gitmodules submodule.rockbox.url)
	for path in ${ROCKBOX:+"$ROCKBOX"} "$fb/rockbox"; do
		if git -C "$path" cat-file -e "$rb_sha^{commit}" 2>/dev/null &&
			[ "$(git -C "$path" rev-parse --show-toplevel)" = "$(cd "$path" && pwd -P)" ]; then
			rb_src=$path
			break
		fi
	done
	git init --quiet "$work/freeboot/rockbox"
	if [ -n "$rb_src" ]; then
		echo "Rockbox ${rb_sha:0:10} from $rb_src"
		git -C "$work/freeboot/rockbox" fetch --quiet --no-tags "$(cd "$rb_src" && pwd -P)" "$rb_sha"
	else
		echo "Rockbox ${rb_sha:0:10} from $rb_url"
		git -C "$work/freeboot/rockbox" fetch --quiet --no-tags --depth 1 "$rb_url" "$rb_sha"
	fi
	git -C "$work/freeboot/rockbox" checkout --quiet --detach FETCH_HEAD

	if ! (
		cd "$work/freeboot"
		export HOME="$work/home" GIT_CONFIG_NOSYSTEM=1
		export GIT_AUTHOR_NAME=wheelhouse GIT_AUTHOR_EMAIL=wheelhouse@localhost
		export GIT_COMMITTER_NAME=wheelhouse GIT_COMMITTER_EMAIL=wheelhouse@localhost
		scripts/setup.sh && OUT="$work/install.dfu" scripts/build_inplace.sh
	) >"$work/build.log" 2>&1; then
		cat "$work/build.log" >&2
		echo "FAILED: freeboot's build (above)" >&2
		exit 1
	fi

	local got
	got=$(sha256 "$work/install.dfu")
	if [ "$got" != "$PIN" ]; then
		cat >&2 <<EOF
install.dfu from freeboot $version is not the pinned build:
    sha256 $got
    pinned $PIN
Nothing was put in assets/payloads. The pinned build is freeboot at the
submodule's commit, built with Fedora 45's arm-none-eabi-gcc 15.2.0; this
one used $("$gcc" --version | sed -n 1p).
For a new freeboot release: check its build on a device, then set
InstallDFUPin (internal/device/install_dfu.go) to the hash above.
EOF
		exit 1
	fi
	mkdir -p "$(dirname "$OUT")"
	cp "$work/install.dfu" "$OUT"
	echo "$OUT: $(wc -c <"$OUT" | tr -d ' ') bytes, the pinned build ($PIN)"
}

case "${1:-build}" in
build) build ;;
check) check ;;
*)
	sed -n '4,32p' "$0" >&2
	exit 2
	;;
esac
