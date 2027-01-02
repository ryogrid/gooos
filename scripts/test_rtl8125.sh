#!/bin/bash
# scripts/test_rtl8125.sh -- RTL8125 driver against the model in QEMU.
#
# Needs a QEMU with that model, see scripts/qemu_rtl8125/build.sh:
#
#   QEMU=.../build-gooos/qemu-system-x86_64 bash scripts/test_rtl8125.sh
#
# For each chip generation: link, DHCP, a 10,000-byte download with wget, and
# 600 datagrams through the kernel's UDP echo server, which takes both rings
# around several times. One more case lets the
# transmitter hang and expects the driver to restart the chip.
#
# A pass means that the driver and the model agree, not that the real chip
# does. Run "make build" first.

set -u
cd "$(dirname "$0")/.."

OUT=tmp/rtl8125
. scripts/uefi_lib.sh

if ! "$QEMU" -device help 2>/dev/null | grep -q '"rtl8125"'; then
    echo "result: SKIP (this QEMU has no rtl8125 model)"
    exit 0
fi
uefi_setup

mkdir -p "$OUT/www"
head -c 10000 /dev/urandom >"$OUT/www/big"
HTTP_PORT=${HTTP_PORT:-18125}
python3 -m http.server "$HTTP_PORT" --bind 127.0.0.1 --directory "$OUT/www" \
    >"$OUT/http.log" 2>&1 &
HTTP_PID=$!
trap 'kill $HTTP_PID 2>/dev/null' EXIT

keys() { # TEXT: QEMU key names, one per line
    local i c
    for ((i = 0; i < ${#1}; i++)); do
        c=${1:i:1}
        case $c in
        ' ') echo spc ;;
        .) echo dot ;;
        /) echo slash ;;
        :) echo shift-semicolon ;;
        *) echo "$c" ;;
        esac
    done
}

chip() { # CASE XID NAME UDP-PORT EXTRA-DEVICE-OPTIONS
    boot "$1" "" -L /usr/share/qemu -L /usr/share/seabios \
        -device usb-kbd,bus=x.0 -nic none \
        -netdev "user,id=n,hostfwd=udp:127.0.0.1:$4-:7" \
        -device "rtl8125,netdev=n,xid=$2$5"
}

full() { # CASE XID NAME UDP-PORT
    chip "$1" "$2" "$3" "$4" ""
    if wait_for "$1" 'dmesg. shows' && wait_for "$1" "$3: link up, 2500"; then
        type_line "$1" d h c p
        wait_for "$1" 'IP += 10.0.2.15'
        type_line "$1" $(keys "wget http://10.0.2.2:$HTTP_PORT/big")
        wait_for "$1" 'child exit code' 2
        type_line "$1" $(keys "wc big")
        wait_for "$1" ' 10000( |$)'
        python3 - "$4" <<'PY' || echo "  $1: UDP echo failed" >>"$OUT/$1.fail"
import socket, sys
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.connect(("127.0.0.1", int(sys.argv[1])))
s.settimeout(3)
lost = 0
for n in range(600):
    data = bytes((i * 7 + n) % 251 for i in range(1 + n * 37 % 1400))
    s.send(data)
    try:
        if s.recv(2048) != data:
            sys.exit("datagram %d came back changed" % n)
    except socket.timeout:
        lost += 1
print("  600 datagrams, lost", lost)
sys.exit(lost > 3)
PY
    fi
    stop
}

case_a() { full a 0x609 RTL8125A 28125; }
case_b() { full b 0x641 RTL8125B 28126; }
case_bp() { full bp 0x681 RTL8125BP 28127; }
case_d1() { full d1 0x688 RTL8125D 28128; }
case_d2() { full d2 0x689 RTL8125D 28129; }

case_stuck() {
    chip stuck 0x688 RTL8125D 28130 ",stuck-after=3"
    if wait_for stuck 'dmesg. shows' && wait_for stuck 'link up, 2500'; then
        type_line stuck d h c p
        wait_for stuck 'IP += 10.0.2.15'
        type_line stuck $(keys "wget http://10.0.2.2:$HTTP_PORT/big")
        wait_for stuck 'transmit stuck, restarting' &&
            wait_for stuck 'link up, 2500' 2 &&
            wait_for stuck 'child exit code' 2 &&
            type_line stuck $(keys "wget http://10.0.2.2:$HTTP_PORT/big") &&
            wait_for stuck 'child exit code' 3 &&
            type_line stuck $(keys "wc big") &&
            wait_for stuck ' 10000( |$)'
    fi
    stop
}

run_cases ${CASES:-a b bp d1 d2 stuck}
