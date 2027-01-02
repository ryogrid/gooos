// src/screen.go -- The 80x25 cells behind every console writer.
//
// A cell is a VGA text-mode word: character in the low byte, attribute
// in the high byte. Cells live in VGA text memory, or, on a machine that
// booted with a framebuffer, in a shadow array that fbcon.go draws from.
// These functions take no lock: console code holds vgaLock, and fault
// handlers must be able to print whatever state the kernel is in.
//
// Design: impldoc/real_machine/02_framebuffer_console.md.

package main

import "unsafe"

// screenCells is the shadow copy, used only with a framebuffer.
var screenCells [vgaCells]uint16

// bootLogOnScreen sends the kernel log to the console until the shell
// clears it. After a Multiboot 2 boot the screen may be the only place
// where a boot that stops can be seen. vgaWriteLine is off meanwhile.
var bootLogOnScreen bool

// screenInit selects the output device. Runs once, after mmioInit.
func screenInit() {
	fbInit()
	bootLogOnScreen = bootIsMB2
}

// screenGet returns the cell at offset, 0 <= offset < vgaCells.
//
//go:nosplit
func screenGet(offset int) uint16 {
	if fbActive {
		return screenCells[offset]
	}
	return (*[vgaCells]uint16)(unsafe.Pointer(vgaAddr))[offset]
}

// screenSet stores a cell and makes it visible. A framebuffer cell that
// already has the value is not drawn again.
//
//go:nosplit
func screenSet(offset int, cell uint16) {
	if fbActive {
		if screenCells[offset] != cell {
			screenCells[offset] = cell
			fbDrawCell(offset)
		}
		return
	}
	(*[vgaCells]uint16)(unsafe.Pointer(vgaAddr))[offset] = cell
}

// screenCursor shows the cursor at a cell, or hides it if offset < 0.
func screenCursor(offset int) {
	if fbActive {
		fbSetCursor(offset)
		return
	}
	if offset < 0 {
		// Disable the hardware cursor: bit 5 of CRTC register 0x0A.
		outb(0x3D4, 0x0A)
		outb(0x3D5, 0x20)
		return
	}
	// Enable it with a standard underline shape (scanlines 14-15).
	// Register 0x0A bit 5 = cursor-disable; clear it and set the start
	// scanline. Register 0x0B sets the end scanline. Needed because QEMU
	// may boot with the cursor disabled or with start > end (which also
	// hides it).
	outb(0x3D4, 0x0A)
	outb(0x3D5, 14)
	outb(0x3D4, 0x0B)
	outb(0x3D5, 15)
	// Position: high byte = 0x0E, low = 0x0F.
	outb(0x3D4, 0x0F)
	outb(0x3D5, uint8(offset&0xFF))
	outb(0x3D4, 0x0E)
	outb(0x3D5, uint8((offset>>8)&0xFF))
}
