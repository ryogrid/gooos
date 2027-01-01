#!/usr/bin/env bash
# scripts/test_spinlock_contention.sh -- contended-acquire test for the
# spinlock in src/stubs.S.
#
# Runs on the host: no kernel build, TinyGo or QEMU needed. Assembles
# src/stubs.S as the Makefile does, keeps only spinlockAcquire and
# spinlockRelease global, and links them to spinlock_contention.c.
#
# Exits 0 on PASS, 1 on FAIL.

set -eu

cd "$(dirname "$0")/.."
DIR="tmp/spinlock_contention"
mkdir -p "$DIR"

as --64 src/stubs.S -o "$DIR/stubs.o"
# stubs.S also defines write, mmap, memcpy, ... which would replace libc's.
objcopy --keep-global-symbol=spinlockAcquire \
        --keep-global-symbol=spinlockRelease \
        "$DIR/stubs.o" "$DIR/spinlock.o"
# The other stubs refer to linker.ld symbols; nothing here calls them.
"${CC:-gcc}" -O2 -Wall -Wextra -no-pie -pthread \
    -Wl,--unresolved-symbols=ignore-all \
    scripts/spinlock_contention.c "$DIR/spinlock.o" -o "$DIR/test"

if timeout 120 "$DIR/test"; then
    echo "result: PASS"
else
    echo "result: FAIL"
    exit 1
fi
