// src/bootinfo.go -- Multiboot 2 boot information and kernel options.
//
// boot.S keeps the loader's magic value and a copy of the information
// structure. bootInfoParse reads the tags the kernel needs: command
// line, memory map, framebuffer, and ACPI RSDP. On a Multiboot 1 boot
// (the BIOS ISO, qemu -kernel) nothing is parsed, and the defaults
// below describe the classic PC environment.
//
// Design: impldoc/real_machine/01_boot_and_platform.md.

package main

import "unsafe"

const (
	multiboot2Magic = uint32(0x36D76289)
	bootInfoMax     = 32768 // size of the copy in boot.S
)

// Multiboot 2 tag types.
const (
	mb2TagEnd         = 0
	mb2TagCmdline     = 1
	mb2TagMmap        = 6
	mb2TagFramebuffer = 8
	mb2TagAcpiOld     = 14
	mb2TagAcpiNew     = 15
)

// bootFramebuffer describes the linear framebuffer set up by the
// firmware. Addr is 0 if there is none.
type bootFramebuffer struct {
	Addr                uint64
	Pitch               uint32
	Width, Height       uint32
	Bpp, Type           uint8
	RedPos, RedSize     uint8
	GreenPos, GreenSize uint8
	BluePos, BlueSize   uint8
}

// Kernel options, set from words on the command line.
var (
	optNoSMP     bool // nosmp
	optNoUSB     bool // nousb
	optNoNet     bool // nonet
	optNet1G     bool // net=1g
	optTickLAPIC bool // tick=lapic
)

var (
	// bootIsMB2 is true when the loader used the Multiboot 2 protocol,
	// which is how gooos is booted on UEFI machines.
	bootIsMB2 bool

	bootFB bootFramebuffer

	// bootRSDP is the address of the RSDP copy inside the boot
	// information, or 0.
	bootRSDP uintptr

	// bootMmap is the address of the first memory map entry (0 if there
	// is no map), with bootMmapLen bytes of entries of bootMmapEntry
	// bytes each.
	bootMmap      uintptr
	bootMmapLen   uintptr
	bootMmapEntry uintptr
)

// bootMagicValue returns EAX as it was at kernel entry. boot.S.
//
//go:linkname bootMagicValue bootMagicValue
func bootMagicValue() uint32

// bootInfoAddr returns the address of the copied information. boot.S.
//
//go:linkname bootInfoAddr bootInfoAddr
func bootInfoAddr() uintptr

//go:nosplit
func memRead8(addr uintptr) uint8 { return *(*uint8)(unsafe.Pointer(addr)) }

//go:nosplit
func memRead16(addr uintptr) uint16 { return *(*uint16)(unsafe.Pointer(addr)) }

//go:nosplit
func memRead32(addr uintptr) uint32 { return *(*uint32)(unsafe.Pointer(addr)) }

//go:nosplit
func memRead64(addr uintptr) uint64 { return *(*uint64)(unsafe.Pointer(addr)) }

// bootInfoParse walks the Multiboot 2 tags. Called first thing in
// main(); allocates nothing and prints nothing.
func bootInfoParse() {
	if bootMagicValue() != multiboot2Magic {
		return
	}
	bootIsMB2 = true

	base := bootInfoAddr()
	total := uintptr(memRead32(base))
	if total > bootInfoMax {
		total = bootInfoMax
	}
	for off := uintptr(8); off+8 <= total; {
		tag := base + off
		typ := memRead32(tag)
		size := uintptr(memRead32(tag + 4))
		if typ == mb2TagEnd || size < 8 || off+size > total {
			return
		}
		switch typ {
		case mb2TagCmdline:
			bootParseOptions(tag+8, size-8)
		case mb2TagMmap:
			if size >= 16 {
				bootMmapEntry = uintptr(memRead32(tag + 8))
				bootMmap = tag + 16
				bootMmapLen = size - 16
			}
		case mb2TagFramebuffer:
			if size >= 31 {
				bootParseFramebuffer(tag, size)
			}
		case mb2TagAcpiOld:
			if bootRSDP == 0 {
				bootRSDP = tag + 8
			}
		case mb2TagAcpiNew:
			bootRSDP = tag + 8
		}
		off += (size + 7) &^ 7
	}
}

func bootParseFramebuffer(tag, size uintptr) {
	bootFB.Addr = memRead64(tag + 8)
	bootFB.Pitch = memRead32(tag + 16)
	bootFB.Width = memRead32(tag + 20)
	bootFB.Height = memRead32(tag + 24)
	bootFB.Bpp = memRead8(tag + 28)
	bootFB.Type = memRead8(tag + 29)
	if bootFB.Type == 1 && size >= 38 { // direct RGB
		bootFB.RedPos = memRead8(tag + 32)
		bootFB.RedSize = memRead8(tag + 33)
		bootFB.GreenPos = memRead8(tag + 34)
		bootFB.GreenSize = memRead8(tag + 35)
		bootFB.BluePos = memRead8(tag + 36)
		bootFB.BlueSize = memRead8(tag + 37)
	}
}

// bootParseOptions looks at each space-separated word of the
// NUL-terminated command line at addr.
func bootParseOptions(addr, max uintptr) {
	start := uintptr(0)
	for i := uintptr(0); i <= max; i++ {
		var c byte
		if i < max {
			c = memRead8(addr + i)
		}
		if c != 0 && c != ' ' {
			continue
		}
		bootOption(addr+start, i-start)
		start = i + 1
		if c == 0 {
			return
		}
	}
}

func bootOption(addr, n uintptr) {
	switch {
	case bootWordIs(addr, n, "nosmp"):
		optNoSMP = true
	case bootWordIs(addr, n, "nousb"):
		optNoUSB = true
	case bootWordIs(addr, n, "nonet"):
		optNoNet = true
	case bootWordIs(addr, n, "net=1g"):
		optNet1G = true
	case bootWordIs(addr, n, "tick=lapic"):
		optTickLAPIC = true
	}
}

func bootWordIs(addr, n uintptr, word string) bool {
	if n != uintptr(len(word)) {
		return false
	}
	for i := 0; i < len(word); i++ {
		if memRead8(addr+uintptr(i)) != word[i] {
			return false
		}
	}
	return true
}

// bootInfoLog prints what the loader passed. Separate from parsing
// because the console and the log are not up yet at that point.
func bootInfoLog() {
	if !bootIsMB2 {
		serialPrintln("BOOT: Multiboot 1")
		return
	}
	s := "BOOT: Multiboot 2, options:"
	if optNoSMP {
		s += " nosmp"
	}
	if optNoUSB {
		s += " nousb"
	}
	if optNoNet {
		s += " nonet"
	}
	if optNet1G {
		s += " net=1g"
	}
	if optTickLAPIC {
		s += " tick=lapic"
	}
	serialPrintln(s)
	if bootFB.Addr != 0 {
		serialPrintln("BOOT: framebuffer 0x" + hextoa(bootFB.Addr) + " " +
			utoa(uint64(bootFB.Width)) + "x" + utoa(uint64(bootFB.Height)) +
			" pitch=" + utoa(uint64(bootFB.Pitch)) +
			" bpp=" + utoa(uint64(bootFB.Bpp)) +
			" type=" + utoa(uint64(bootFB.Type)) +
			" rgb=" + utoa(uint64(bootFB.RedPos)) + "/" +
			utoa(uint64(bootFB.GreenPos)) + "/" + utoa(uint64(bootFB.BluePos)))
	}
}
