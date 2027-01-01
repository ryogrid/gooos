#!/usr/bin/env bash
# scripts/test_pipe_shell.sh -- pipelines in which one side has to wait.
#
# Enables runPipeTest, which makes the shell run these at boot:
#   sleeptest | wc              wc reads while the pipe is still empty
#   tinyc pipe.tc | sleeptest   tinyc fills the pipe, then loses its reader
#   tinyc pipe.tc | cat | wc    8890 bytes through two 4 KiB pipes
# Every boot must print the right counts and reach the last command, on
# one CPU and on four.
#
# Usage: scripts/test_pipe_shell.sh [BOOTS]   (default 5, per CPU count)
# Exits 0 on PASS, 1 on FAIL.

set -u

BOOTS="${1:-5}"
OUT="tmp/serial_pipe_shell.log"
CONF="src/preempt_config.go"
BACKUP="tmp/preempt_config_pipe_shell.go.bak"

# shellcheck source=harness_lib.sh
. "$(dirname "$0")/harness_lib.sh"
harness_recover_stale_backup "$CONF"

mkdir -p tmp
rm -f "$OUT" "$BACKUP"

cp "$CONF" "$BACKUP"
PID=""
cleanup() {
    if [ -n "$PID" ]; then
        kill "$PID" 2>/dev/null
        wait "$PID" 2>/dev/null
    fi
    if [ -f "$BACKUP" ]; then
        mv "$BACKUP" "$CONF"
        rm -f tmp/kernel.iso
    fi
}
trap cleanup EXIT

sed -i 's/const runPipeTest = false/const runPipeTest = true/' "$CONF"
if ! grep -q 'const runPipeTest = true' "$CONF"; then
    echo "FAIL: could not enable runPipeTest"
    exit 1
fi

rm -f tmp/kernel.iso
make iso >/dev/null 2>&1 || { echo "FAIL: make iso"; exit 1; }

FAILED=0
for SMP in 1 4; do
    for i in $(seq 1 "$BOOTS"); do
        rm -f "$OUT"
        qemu-system-x86_64 \
            -cdrom tmp/kernel.iso \
            -serial "file:$OUT" \
            -display none \
            -no-reboot \
            -smp "$SMP" &
        PID=$!

        for _ in $(seq 1 300); do
            grep -qE '^POST_PIPE_OK|scheduler is disabled' "$OUT" 2>/dev/null && break
            kill -0 "$PID" 2>/dev/null || break
            sleep 0.1
        done
        kill "$PID" 2>/dev/null
        wait "$PID" 2>/dev/null
        PID=""

        END="ok"
        grep -q '^POST_PIPE_OK' "$OUT" || END="stopped early"
        grep -q '^2000 2000 8890' "$OUT" || END="$END, no count from tinyc | cat | wc"
        grep -q '^8 32 222' "$OUT" || END="$END, no count from sleeptest | wc"
        echo "smp=$SMP boot $i: $END"
        if [ "$END" != "ok" ]; then
            FAILED=$((FAILED + 1))
            cp "$OUT" "tmp/serial_pipe_shell_fail.log"
        fi
    done
done

echo "test_pipe_shell: boots=$((BOOTS * 2)) failed=$FAILED"
if [ "$FAILED" -eq 0 ]; then
    echo "result: PASS"
    exit 0
fi
echo "result: FAIL"
echo "--- serial log tail of the last failed boot ---"
tail -20 "tmp/serial_pipe_shell_fail.log"
exit 1
