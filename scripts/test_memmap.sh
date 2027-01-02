#!/bin/bash
# scripts/test_memmap.sh -- Host test of src/memmap.go with made-up memory maps.
#
# Checks that the usable regions leave out every reserved range, including
# ranges that overlap available ones, as firmware tables do. Needs Go only.

set -eu
cd "$(dirname "$0")/.."
DIR=tmp/memmap_test
rm -rf "$DIR"
mkdir -p "$DIR"
cp src/memmap.go "$DIR/"
cat >"$DIR/go.mod" <<'EOF'
module memmaptest

go 1.22
EOF
cat >"$DIR/main.go" <<'EOF'
package main

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
)

const pageSize = uintptr(4096)

var (
	table                                []byte
	bootMmap, bootMmapLen, bootMmapEntry uintptr
)

func memRead32(a uintptr) uint32 { return binary.LittleEndian.Uint32(table[a-1:]) }
func memRead64(a uintptr) uint64 { return binary.LittleEndian.Uint64(table[a-1:]) }
func serialPrintln(string)       {}
func hextoa(uint64) string       { return "" }
func utoa(uint64) string         { return "" }

type entry struct {
	base, length uint64
	typ          uint32
}

func load(m []entry) {
	table = nil
	for _, e := range m {
		var b [24]byte
		binary.LittleEndian.PutUint64(b[:], e.base)
		binary.LittleEndian.PutUint64(b[8:], e.length)
		binary.LittleEndian.PutUint32(b[16:], e.typ)
		table = append(table, b[:]...)
	}
	bootMmap, bootMmapEntry, bootMmapLen = 1, 24, uintptr(len(table))
	memRegions, memRegionsLen = [maxMemRegions]memRegion{}, 0
}

// usable is the definition: inside an available entry, outside all others.
func usable(m []entry, page uint64) bool {
	ok := false
	for _, e := range m {
		if e.typ == 1 {
			ok = ok || e.base <= page && page+4096 <= e.base+e.length
		} else if e.length > 0 && e.base < page+4096 && page < e.base+e.length {
			return false
		}
	}
	return ok
}

func check(name string, m []entry, floor uint64) {
	load(m)
	memMapInit(uintptr(floor))
	last := uintptr(0)
	got := map[uint64]bool{}
	for _, r := range memRegions[:memRegionsLen] {
		if r.start < last || r.start >= r.end {
			fail(name, "regions are not sorted")
		}
		last = r.end
		for p := r.start; p < r.end; p += pageSize {
			got[uint64(p)] = true
		}
	}
	for p := floor; p < uint64(identityLimit); p += 4096 {
		if usable(m, p) != got[p] {
			fail(name, fmt.Sprintf("page %#x: usable %v, offered %v", p, usable(m, p), got[p]))
		}
	}
}

func fail(name, what string) {
	fmt.Println("FAIL", name+":", what)
	os.Exit(1)
}

func main() {
	// Like a Ryzen laptop: small reserved areas in low memory.
	check("ryzen", []entry{
		{0, 0x9F000, 1}, {0x9F000, 0x61000, 2}, {0x100000, 0x9B1F000, 1},
		{0x9C1F000, 0x1E1000, 2}, {0x9E00000, 0x100000, 1},
		{0x9F00000, 0x10000, 4}, {0x9F10000, 0x2E000000, 1},
		{0x38000000, 0x1000000, 3}, {0x39000000, 0x90000000, 1},
		{0x100000000, 0x300000000, 1},
	}, 0x10A2000)
	check("overlap", []entry{
		{0x100000, 0x3FF00000, 1}, {0x2000800, 0x1000, 2}, {0x1FFF000, 0x3000, 2},
		{0x10000000, 0x0, 2}, {0x3FFFF000, 0x2000, 2},
	}, 0x10A2000)
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 200; i++ {
		m := []entry{{0x100000, 0x50000000, 1}}
		for n := rng.Intn(20); n > 0; n-- {
			m = append(m, entry{uint64(rng.Intn(0x48000000)), uint64(rng.Intn(0x400000)), uint32(2 + rng.Intn(3))})
		}
		check(fmt.Sprint("random ", i), m, 0x10A2000)
	}
	if memRangeAvailable(0x8000, 0x1000) {
		fail("trampoline", "0x8000 is not in the map")
	}
	fmt.Println("result: PASS")
}
EOF
cd "$DIR"
go run .
