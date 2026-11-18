# SPDX-License-Identifier: GPL-3.0-or-later
#
# Cross-build environment for wheelhouse.exe and wheelhouse-cli.exe
# (scripts/windows-build.sh, for development): Go with the MinGW-w64
# toolchain and MinGW's libusb (libusb-1.0.dll beside the exes; releases
# link it in, on Windows).
ARG FEDORA=45
FROM registry.fedoraproject.org/fedora:${FEDORA}

RUN dnf -y install --setopt=install_weak_deps=False \
        golang git mingw64-gcc mingw64-libusb1 \
    && dnf clean all

ENV GOTOOLCHAIN=local GOFLAGS=-buildvcs=false \
    GOOS=windows GOARCH=amd64 CGO_ENABLED=1 \
    CC=x86_64-w64-mingw32-gcc PKG_CONFIG=x86_64-w64-mingw32-pkg-config
WORKDIR /src
