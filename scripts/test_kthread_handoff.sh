#!/usr/bin/env bash
# scripts/test_kthread_handoff.sh -- regression test for handing a
# Ring-3 host kthread from one AP to another (src/kthread_switch.S).
#
# A yielding or parking thread is visible to other CPUs before its own
# CPU has left it. Without the SavedRSP hand-off in kschedSwitch, a
# second AP runs the thread from a stale stack pointer, or the first AP
# keeps running on the PML4 of a process that has since exited. Either
# one ends in a triple fault or in a thread that never wakes up.
#
# The window is a few instructions wide, so a plain boot hits it only
# now and then. This test assembles kthread_switch.S with
# KSCHED_HANDOFF_DELAY, which makes the APs linger inside the window,
# and boots `smpprobe` under -smp 4 several times. Every boot must get
# as far as the command after smpprobe.
#
# Usage: scripts/test_kthread_handoff.sh [BOOTS]   (default 10)
# Exits 0 on PASS, 1 on FAIL.

set -u

BOOTS="${1:-10}"
OUT="tmp/serial_kthread_handoff.log"
CONF="src/preempt_config.go"
BACKUP="tmp/preempt_config_kthread_handoff.go.bak"

# shellcheck source=harness_lib.sh
. "$(dirname "$0")/harness_lib.sh"
harness_recover_stale_backup "$CONF"

mkdir -p tmp
rm -f "$OUT" "$BACKUP"

# The delayed object must never end up in a normal build.
drop_kernel() {
    rm -f tmp/kthread_switch.o tmp/kernel.bin tmp/kernel.iso
}

cp "$CONF" "$BACKUP"
PID=""
cleanup() {
    if [ -n "$PID" ]; then
        kill "$PID" 2>/dev/null
        wait "$PID" 2>/dev/null
    fi
    if [ -f "$BACKUP" ]; then
        mv "$BACKUP" "$CONF"
    fi
    drop_kernel
}
trap cleanup EXIT

sed -i 's/const runSMPProbeShellTest = false/const runSMPProbeShellTest = true/' "$CONF"
if ! grep -q 'const runSMPProbeShellTest = true' "$CONF"; then
    echo "FAIL: could not enable runSMPProbeShellTest"
    exit 1
fi

drop_kernel
# Only this one object gets the delay; make iso then links it as it is.
make tmp/kthread_switch.o AS="as --defsym KSCHED_HANDOFF_DELAY=300000" \
    >/dev/null 2>&1 || { echo "FAIL: assemble kthread_switch.S"; exit 1; }
make iso >/dev/null 2>&1 || { echo "FAIL: make iso"; exit 1; }

FAILED=0
for i in $(seq 1 "$BOOTS"); do
    rm -f "$OUT"
    # No -no-shutdown: QEMU then exits on a triple fault.
    qemu-system-x86_64 \
        -cdrom tmp/kernel.iso \
        -serial "file:$OUT" \
        -display none \
        -no-reboot \
        -smp 4 &
    PID=$!

    OK=0
    END="no progress"
    for _ in $(seq 1 300); do
        if grep -q '^POST_SMPPROBE_OK' "$OUT" 2>/dev/null; then
            OK=1
            break
        fi
        if ! kill -0 "$PID" 2>/dev/null; then
            END="triple fault"
            break
        fi
        sleep 0.1
    done
    kill "$PID" 2>/dev/null
    wait "$PID" 2>/dev/null
    PID=""

    WORKERS=$(grep -cE '^worker-[0-9]+: cpuID=' "$OUT" 2>/dev/null || true)
    [ "$OK" -eq 1 ] && END="ok"
    echo "boot $i: $END, worker_lines=${WORKERS:-0}"
    if [ "$OK" -ne 1 ]; then
        FAILED=$((FAILED + 1))
        cp "$OUT" "tmp/serial_kthread_handoff_fail.log"
    fi
done

echo "test_kthread_handoff: boots=$BOOTS failed=$FAILED"
if [ "$FAILED" -eq 0 ]; then
    echo "result: PASS"
    exit 0
fi
echo "result: FAIL"
echo "--- serial log tail of the last failed boot ---"
tail -20 "tmp/serial_kthread_handoff_fail.log"
exit 1
