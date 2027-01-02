#!/bin/bash
# scripts/test_uefi_boot.sh -- Boot the USB image under UEFI in QEMU.
#
# Starts tmp/gooos-usb.img as a USB disk behind an xHCI controller, with the
# PS/2 controller removed, so that every key has to come through the USB
# driver. Checks the serial log and, from a screenshot, that the framebuffer
# shows text. Each case is one boot; they run side by side.
#
# Needs OVMF (Ubuntu package: ovmf) and what scripts/make_usb.sh needs.
# Run "make build" first. Takes one to two minutes.

set -u
cd "$(dirname "$0")/.."

OUT=tmp/uefi
. scripts/uefi_lib.sh
uefi_setup

case_keyboard() {
    boot keyboard "" -device usb-kbd,bus=x.0
    if wait_for keyboard 'dmesg. shows'; then
        expect keyboard 'BOOT: Multiboot 2'
        expect keyboard 'USB: 1 controllers, 1 keyboards'
        expect keyboard 'CPUs: +4 at .*tick from PIT'
        expect_text keyboard
        ls_works keyboard 1
    fi
    stop
}

case_hub() {
    boot hub "" -device usb-hub,bus=x.0,port=3
    if wait_for hub 'dmesg. shows'; then
        expect hub 'USB: port .* hub'
        hmp hub "device_add usb-kbd,id=k1,bus=x.0,port=3.2"
        wait_for hub 'keyboard$' && ls_works hub 1
        hmp hub "device_del k1"
        wait_for hub 'keyboard unplugged'
        hmp hub "device_add usb-kbd,id=k2,bus=x.0,port=3.4"
        wait_for hub 'keyboard$' 2 && ls_works hub 2
    fi
    stop
}

case_lapic() {
    boot lapic "tick=lapic" -device usb-kbd,bus=x.0
    if wait_for lapic 'dmesg. shows'; then
        expect lapic 'tick from local APIC'
        ls_works lapic 1
    fi
    stop
}

case_nosmp() {
    boot nosmp "nosmp" -device usb-kbd,bus=x.0
    if wait_for nosmp 'dmesg. shows'; then
        expect nosmp 'CPUs: +1 at'
        ls_works nosmp 1
    fi
    stop
}

run_cases ${CASES:-keyboard hub lapic nosmp}
