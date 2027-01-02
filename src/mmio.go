// src/mmio.go -- Kernel window for device memory.
//
// Device registers and the framebuffer can be anywhere in the physical
// address space. They are mapped into PML4 slot 1, which every process
// shares with the kernel (see newProcPML4), so that they are reachable
// whatever page table is active and cannot collide with user addresses.
//
// Design: impldoc/real_machine/01_boot_and_platform.md section 4.

package main

import (
	"runtime/volatile"
	"unsafe"
)

const (
	mmioPML4Slot   = uintptr(1)
	mmioWindowBase = mmioPML4Slot << 39 // 0x80_0000_0000
	mmioWindowEnd  = mmioWindowBase + 1<<30

	// Page attribute table: entry 4 is write-combining, entries 0-3
	// keep their reset values (WB, WT, UC-, UC).
	ia32PAT       = 0x277
	patValue      = uint64(0x0007040100070406)
	pagePATBit    = uintptr(1 << 7) // selects entries 4-7 in a 4 KiB PTE
	mmioUncached  = uintptr(pagePresent|pageWrite) | pagePCD | pagePWT
	mmioWriteBack = uintptr(pagePresent | pageWrite)
	mmioWriteComb = uintptr(pagePresent|pageWrite) | pagePATBit
)

var mmioNext = mmioWindowBase

// mmioInit creates the shared page-table entry. Must run on the boot
// page table, after vmInit and before the first process exists.
func mmioInit() {
	patInit()
	pml4 := readCR3() &^ 0xFFF
	slot := (*uint64)(unsafe.Pointer(pml4 + mmioPML4Slot*8))
	if *slot == 0 {
		*slot = uint64(allocPage()) | uint64(pagePresent|pageWrite)
	}
}

// patInit loads the page attribute table on the calling CPU.
//
//go:nosplit
func patInit() {
	wrmsr(ia32PAT, patValue)
}

// mmioMap maps size bytes of physical address space and returns the
// virtual address of phys. mode is one of the mmio* constants. There is
// no unmap. Returns 0 if the window is full.
func mmioMap(phys uint64, size uintptr, mode uintptr) uintptr {
	offset := uintptr(phys) & (pageSize - 1)
	pages := (offset + size + pageSize - 1) / pageSize
	virt := mmioNext
	if virt+pages*pageSize > mmioWindowEnd {
		serialPrintln("MMIO: window full")
		return 0
	}
	// One unmapped page between mappings catches overruns.
	mmioNext += (pages + 1) * pageSize

	frame := uintptr(phys) &^ (pageSize - 1)
	for i := uintptr(0); i < pages; i++ {
		mapPage(virt+i*pageSize, frame+i*pageSize, mode)
	}
	return virt + offset
}

// physMap returns an address through which [phys, phys+size) can be
// read: the identity map if it covers the range, the window otherwise.
func physMap(phys uint64, size uintptr) uintptr {
	if phys+uint64(size) <= uint64(identityLimit) {
		return uintptr(phys)
	}
	return mmioMap(phys, size, mmioWriteBack)
}

// Register and DMA memory access. The volatile operations keep the
// compiler from dropping, merging or reordering them among each other.
// memFence orders them against ordinary loads and stores.

// memFence is a full barrier for the CPU and, being an opaque call, for
// the compiler. Implemented in stubs.S.
//
//go:nosplit
//go:linkname memFence memFence
func memFence()

//go:nosplit
func mmioRead8(addr uintptr) uint8 {
	return volatile.LoadUint8((*uint8)(unsafe.Pointer(addr)))
}

//go:nosplit
func mmioRead16(addr uintptr) uint16 {
	return volatile.LoadUint16((*uint16)(unsafe.Pointer(addr)))
}

//go:nosplit
func mmioRead32(addr uintptr) uint32 {
	return volatile.LoadUint32((*uint32)(unsafe.Pointer(addr)))
}

//go:nosplit
func mmioWrite8(addr uintptr, v uint8) {
	volatile.StoreUint8((*uint8)(unsafe.Pointer(addr)), v)
}

//go:nosplit
func mmioWrite16(addr uintptr, v uint16) {
	volatile.StoreUint16((*uint16)(unsafe.Pointer(addr)), v)
}

//go:nosplit
func mmioWrite32(addr uintptr, v uint32) {
	volatile.StoreUint32((*uint32)(unsafe.Pointer(addr)), v)
}

//go:nosplit
func mmioWrite64(addr uintptr, v uint64) {
	volatile.StoreUint64((*uint64)(unsafe.Pointer(addr)), v)
}
