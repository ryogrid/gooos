#!/bin/bash
# scripts/test_uefi_boot.sh -- Boot the USB image under UEFI in QEMU.
#
# Starts tmp/gooos-usb.img as a USB disk behind an xHCI controller, with the
# PS/2 controller removed, so that every key has to come through the USB
# driver. Checks the serial log and, from a screenshot, that the framebuffer
# shows text. Each case is one boot; they run side by side.
#
# Needs OVMF (Ubuntu package: ovmf) and what scripts/make_usb.sh needs.
# Run "make build" first. Takes about a minute.

set -u
cd "$(dirname "$0")/.."

OVMF_DIR=${OVMF_DIR:-/usr/share/OVMF}
QEMU=${QEMU:-qemu-system-x86_64}
JOBS=${JOBS:-2}
BOOT_SECONDS=${BOOT_SECONDS:-90}
CASES=${CASES:-keyboard hub lapic nosmp}
OUT=tmp/uefi
CODE=$OVMF_DIR/OVMF_CODE_4M.fd
VARS=$OVMF_DIR/OVMF_VARS_4M.fd

for f in "$CODE" "$VARS"; do
    if [ ! -f "$f" ]; then
        echo "test_uefi_boot: SKIP ($f not found)"
        exit 0
    fi
done
rm -rf "$OUT"
mkdir -p "$OUT"
bash scripts/make_usb.sh image "$OUT/base.img" >/dev/null || exit 1

# hmp CASE COMMAND: one QEMU monitor command.
hmp() {
    python3 - "$OUT/$1.mon" "$2" <<'PY'
import socket, sys
s = socket.socket(socket.AF_UNIX)
s.settimeout(5)
s.connect(sys.argv[1])
def prompt():
    data = b""
    while b"(qemu) " not in data:
        data += s.recv(4096)
prompt()
s.sendall(sys.argv[2].encode() + b"\n")
prompt()
PY
}

# type_line CASE KEYS...: sends keys by QEMU name and then Enter.
type_line() {
    local name=$1 key
    shift
    for key in "$@" ret; do
        hmp "$name" "sendkey $key 30"
        sleep 0.15
    done
}

# wait_for CASE PATTERN [COUNT]: until COUNT lines of the log match.
wait_for() {
    local i n
    for ((i = 0; i < BOOT_SECONDS * 2; i++)); do
        # Log lines end in CR LF.
        n=$(tr -d '\r' 2>/dev/null <"$OUT/$1.log" | grep -acE "$2")
        [ "$n" -ge "${3:-1}" ] && return 0
        sleep 0.5
    done
    echo "  $1: no '$2'" >>"$OUT/$1.fail"
    return 1
}

# boot CASE OPTIONS QEMU-ARGS...: starts a machine with the kernel options.
boot() {
    local name=$1 options=$2
    shift 2
    : >"$OUT/$name.log"
    cp "$OUT/base.img" "$OUT/$name.img"
    cp "$VARS" "$OUT/$name.vars"
    sed "s|gooos/kernel.bin\$|gooos/kernel.bin $options|; s|^set timeout=.*|set timeout=0|" \
        grub/usb.cfg >"$OUT/$name.cfg"
    mcopy -o -i "$OUT/$name.img@@1M" "$OUT/$name.cfg" ::/boot/gooos/grub.cfg
    # OVMF with S3 support reserves memory inside the kernel's image.
    "$QEMU" -display none -no-reboot -machine q35,i8042=off -m 2G -smp 4 \
        -global ICH9-LPC.disable_s3=1 \
        -drive "if=pflash,format=raw,readonly=on,file=$CODE" \
        -drive "if=pflash,format=raw,file=$OUT/$name.vars" \
        -serial "file:$OUT/$name.log" \
        -monitor "unix:$OUT/$name.mon,server,nowait" \
        -device qemu-xhci,id=x \
        -drive "if=none,id=stick,format=raw,file=$OUT/$name.img" \
        -device usb-storage,drive=stick,bus=x.0 \
        "$@" >"$OUT/$name.qemu" 2>&1 &
    QEMU_PID=$!
}

stop() {
    kill "$QEMU_PID" 2>/dev/null
    wait "$QEMU_PID" 2>/dev/null
}

expect() { # CASE PATTERN
    grep -aqE "$2" "$OUT/$1.log" || echo "  $1: no '$2'" >>"$OUT/$1.fail"
}

# expect_text CASE: the screen has white pixels on black, as text has.
expect_text() {
    hmp "$1" "screendump $OUT/$1.ppm"
    sleep 1
    python3 - "$OUT/$1.ppm" <<'PY' || echo "  $1: no text on the screen" >>"$OUT/$1.fail"
import sys
data = open(sys.argv[1], "rb").read()
magic, size, depth, pixels = data.split(b"\n", 3)
white = pixels.count(b"\xff\xff\xff")
total = len(pixels) // 3
print("  screen", size.decode(), "white pixels", white)
sys.exit(not 2000 < white < total // 4)
PY
}

ls_works() { # CASE COUNT: types ls, expects its output COUNT times in the log
    type_line "$1" l s
    wait_for "$1" '^wget.elf' "$2"
}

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

status=0
running=0
for name in $CASES; do
    "case_$name" &
    running=$((running + 1))
    if [ "$running" -ge "$JOBS" ]; then
        wait -n
        running=$((running - 1))
    fi
done
wait

for name in $CASES; do
    if [ -e "$OUT/$name.fail" ]; then
        echo "FAIL $name"
        cat "$OUT/$name.fail"
        status=1
    else
        echo "PASS $name"
    fi
done
rm -f "$OUT"/*.img "$OUT"/*.vars
[ "$status" = 0 ] && echo "result: PASS" || echo "result: FAIL (logs in $OUT)"
exit $status
