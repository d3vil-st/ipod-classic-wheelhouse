# SPDX-License-Identifier: GPL-3.0-or-later
#
# Build environment for wheelhouse's GTK4 + libadwaita front end. The
# development packages live in this image, not on the host. Build it on
# the host's own Fedora release (scripts/gtk-build.sh passes it) so the
# binary links against exactly the GTK, libadwaita and libusb runtime
# libraries the host already has.
ARG FEDORA=45
FROM registry.fedoraproject.org/fedora:${FEDORA}

RUN dnf -y install --setopt=install_weak_deps=False \
        golang gcc git pkgconf-pkg-config \
        gtk4-devel libadwaita-devel libusb1-devel \
    && dnf clean all

# Use the image's Go; never download another toolchain.
ENV GOTOOLCHAIN=local GOFLAGS=-buildvcs=false
WORKDIR /src
