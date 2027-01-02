// src/memmap.go -- Usable physical memory for the page allocator.
//
// Builds a short list of regions from the boot loader's memory map.
// The bump allocator in vm.go walks that list instead of assuming that
// everything from the end of the kernel to 1 GiB is RAM.
//
// Design: impldoc/real_machine/01_boot_and_platform.md section 3.

package main

const (
	identityLimit  = uintptr(0x40000000) // end of the boot identity map
	maxMemRegions  = 32
	mb2MemAvail    = 1
	maxMmapEntries = 512 // sanity bound on the loader's table
)

type memRegion struct{ start, end uintptr }

var (
	memRegions    [maxMemRegions]memRegion
	memRegionsLen int
	memRegionCur  int // region nextFreePage points into
)

// memMapEntry returns entry i of the boot memory map.
func memMapEntry(i uintptr) (base, length uint64, typ uint32) {
	p := bootMmap + i*bootMmapEntry
	return memRead64(p), memRead64(p + 8), memRead32(p + 16)
}

func memMapCount() uintptr {
	if bootMmap == 0 || bootMmapEntry < 20 {
		return 0
	}
	n := bootMmapLen / bootMmapEntry
	if n > maxMmapEntries {
		n = maxMmapEntries
	}
	return n
}

// memMapInit fills memRegions with the usable pages in
// [floor, identityLimit). Allocates and prints nothing.
func memMapInit(floor uintptr) {
	n := memMapCount()
	if n == 0 {
		memRegions[0] = memRegion{floor, identityLimit}
		memRegionsLen = 1
		return
	}
	for i := uintptr(0); i < n; i++ {
		base, length, typ := memMapEntry(i)
		if typ != mb2MemAvail || base >= uint64(identityLimit) {
			continue
		}
		end := base + length
		if end > uint64(identityLimit) || end < base {
			end = uint64(identityLimit)
		}
		start := uintptr(base)
		if start < floor {
			start = floor
		}
		memAddUsable(start, uintptr(end), n)
	}
}

// memAddUsable adds [start, end) minus everything that a non-available
// entry covers. Firmware tables do contain overlaps.
func memAddUsable(start, end, n uintptr) {
	start = (start + pageSize - 1) &^ (pageSize - 1)
	end &^= pageSize - 1
	for start < end {
		// Find the first reserved range that intersects [start, end).
		holeStart, holeEnd := end, end
		for i := uintptr(0); i < n; i++ {
			base, length, typ := memMapEntry(i)
			if typ == mb2MemAvail || length == 0 || base >= uint64(end) {
				continue
			}
			hs := uintptr(base) &^ (pageSize - 1)
			he := base + length
			if he > uint64(end) || he < base {
				he = uint64(end)
			}
			if uintptr(he) <= start {
				continue
			}
			if hs < start {
				hs = start
			}
			if hs < holeStart {
				holeStart = hs
				holeEnd = (uintptr(he) + pageSize - 1) &^ (pageSize - 1)
			}
		}
		if holeStart > start && memRegionsLen < maxMemRegions {
			memInsertRegion(memRegion{start, holeStart})
		}
		if holeStart >= end {
			return
		}
		start = holeEnd
	}
}

// memInsertRegion keeps memRegions sorted by address.
func memInsertRegion(r memRegion) {
	i := memRegionsLen
	for i > 0 && memRegions[i-1].start > r.start {
		memRegions[i] = memRegions[i-1]
		i--
	}
	memRegions[i] = r
	memRegionsLen++
}

// memRangeAvailable reports whether the memory map lists all of
// [start, start+size) as available RAM. Without a map it says yes.
func memRangeAvailable(start, size uintptr) bool {
	n := memMapCount()
	if n == 0 {
		return true
	}
	covered := false
	for i := uintptr(0); i < n; i++ {
		base, length, typ := memMapEntry(i)
		if typ == mb2MemAvail {
			if base <= uint64(start) && base+length >= uint64(start+size) {
				covered = true
			}
		} else if base < uint64(start+size) && base+length > uint64(start) {
			return false
		}
	}
	return covered
}

// memMapLog prints the usable regions and returns the total in MiB.
func memMapLog() uint64 {
	total := uint64(0)
	for i := 0; i < memRegionsLen; i++ {
		r := memRegions[i]
		total += uint64(r.end - r.start)
		serialPrintln("MEM: usable 0x" + hextoa(uint64(r.start)) +
			"-0x" + hextoa(uint64(r.end)))
	}
	serialPrintln("MEM: " + utoa(total>>20) + " MiB usable below 1 GiB")
	return total >> 20
}
