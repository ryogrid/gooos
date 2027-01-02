#!/bin/bash
# build.sh QEMU-SOURCE-DIR -- Build QEMU 8.2 with the RTL8125 model.
#
# The model is a test tool and not part of the normal build. QEMU's source is
# needed, for example from "apt-get source qemu" on Ubuntu 24.04 (then also
# change "if unpack_edk2_blobs" to "if false" in pc-bios/meson.build, because
# that package leaves the firmware images out). Build dependencies there:
# meson ninja-build libglib2.0-dev libpixman-1-dev libslirp-dev libfdt-dev.
#
# Result: QEMU-SOURCE-DIR/build-gooos/qemu-system-x86_64, for
# scripts/test_rtl8125.sh.

set -e
here=$(cd "$(dirname "$0")" && pwd)
[ -f "${1:-}/hw/net/meson.build" ] || {
    echo "usage: $0 QEMU-SOURCE-DIR" >&2
    exit 2
}
cd "$1"
cp "$here/rtl8125.c" hw/net/gooos_rtl8125.c
grep -q gooos_rtl8125 hw/net/meson.build ||
    echo "system_ss.add(files('gooos_rtl8125.c'))" >> hw/net/meson.build
mkdir -p build-gooos
cd build-gooos
[ -f build.ninja ] || ../configure --target-list=x86_64-softmmu \
    --without-default-features --enable-tcg --enable-slirp --enable-pixman \
    --enable-fdt=system --disable-docs --disable-tools --disable-guest-agent \
    --disable-install-blobs
ninja qemu-system-x86_64
