// src/serial.go -- COM1 serial output for the gooos bare-metal kernel.
//
// Initializes the 16550 UART at COM1 (0x3F8) to 115200 baud, 8N1.
// Provides serialPutChar and serialPrint for kernel logging to the
// host terminal via QEMU's -serial stdio.

package main

// No imports needed now that the task/channel plumbing is gone —
// all serial helpers call stubs.S via package-level //go:linkname
// declarations on their own.

// COM1 port addresses.
const (
	com1Port      = 0x3F8
	com1Data      = com1Port + 0 // Data register (R/W)
	com1IntEn     = com1Port + 1 // Interrupt enable register
	com1FifoCtrl  = com1Port + 2 // FIFO control register
	com1LineCtrl  = com1Port + 3 // Line control register
	com1ModemCtrl = com1Port + 4 // Modem control register
	com1LineStat  = com1Port + 5 // Line status register
	com1Scratch   = com1Port + 7 // Scratch register
)

// serialPresent is false on machines without a COM1 UART. Output then
// goes only to the kernel log (src/klog.go).
var serialPresent bool

// outb writes a byte to an x86 I/O port. Implemented in stubs.S.
//
//go:linkname outb outb
func outb(port uint16, val uint8)

// outbCOM1 is outb for the serial driver, see stubs.S.
//
//go:linkname outbCOM1 outbCOM1
func outbCOM1(port uint16, val uint8)

// inb reads a byte from an x86 I/O port. Implemented in stubs.S.
//
//go:linkname inb inb
func inb(port uint16) uint8

// serialInit initializes COM1 at 115200 baud, 8N1. A UART is there if
// its scratch register holds what was written to it.
func serialInit() {
	outbCOM1(com1Scratch, 0x5A)
	first := inb(com1Scratch)
	outbCOM1(com1Scratch, 0xA5)
	serialPresent = first == 0x5A && inb(com1Scratch) == 0xA5
	if !serialPresent {
		return
	}
	outbCOM1(com1IntEn, 0x00)     // Disable all interrupts
	outbCOM1(com1LineCtrl, 0x80)  // Enable DLAB (set baud rate divisor)
	outbCOM1(com1Data, 0x01)      // Divisor low byte: 1 (115200 baud)
	outbCOM1(com1IntEn, 0x00)     // Divisor high byte: 0
	outbCOM1(com1LineCtrl, 0x03)  // 8 bits, no parity, one stop bit
	outbCOM1(com1FifoCtrl, 0xC7)  // Enable FIFO, clear TX/RX, 14-byte threshold
	outbCOM1(com1ModemCtrl, 0x0B) // DTR + RTS + OUT2
}

// serialPutChar sends a single byte to COM1.
// Waits for the transmit holding register to be empty before writing,
// but not forever: at 115200 baud a byte takes 87 us, and each port read
// about 1 us. A UART that stays busy is not used any more.
func serialPutChar(c byte) {
	if !serialPresent {
		return
	}
	for i := 0; inb(com1LineStat)&0x20 == 0; i++ {
		if i > 1000000 {
			serialPresent = false
			return
		}
	}
	outbCOM1(com1Data, c)
}

// logPutChar writes one byte of kernel output to COM1 and to the
// in-memory log.
//
//go:nosplit
func logPutChar(c byte) {
	klogPutChar(c)
	if bootLogOnScreen {
		// Only CPU 0 runs kernel code at this stage, so vgaLock, which
		// ranks above serialLock, is not needed.
		vgaConsolePutCharLocked(c)
	}
	serialPutChar(c)
}

//go:nosplit
func serialWriteStringUnlocked(s string) {
	for i := 0; i < len(s); i++ {
		logPutChar(s[i])
	}
}

//go:nosplit
func serialWriteBytesUnlocked(b []byte) {
	for i := 0; i < len(b); i++ {
		logPutChar(b[i])
	}
}

// serialLock serializes serialPrint{,ln,Bytes} writes across CPUs
// so concurrent kthreads on different cores don't interleave their
// output mid-line. M5-fix-1: was missing in the kthread-only model
// (pre-M4.1, TinyGo's scheduler held a print lock; that path is
// gone). Acquire/release wraps full lines, not individual bytes,
// so transmit FIFO drain happens with IF=1 (panic-friendly).
var serialLock Spinlock

// serialPrint sends a string to COM1.
func serialPrint(s string) {
	flags := serialLock.Acquire()
	serialWriteStringUnlocked(s)
	serialLock.Release(flags)
}

// serialPrintln sends a string followed by a newline to COM1.
func serialPrintln(s string) {
	flags := serialLock.Acquire()
	serialWriteStringUnlocked(s)
	logPutChar('\r')
	logPutChar('\n')
	serialLock.Release(flags)
}

// serialPrintBytes is the allocation-free sibling of serialPrint.
// Used by ISR-context panic helpers that format into a fixed
// scratch buffer (see src/panic.go).
//
//go:nosplit
func serialPrintBytes(b []byte) {
	flags := serialLock.Acquire()
	serialWriteBytesUnlocked(b)
	serialLock.Release(flags)
}
