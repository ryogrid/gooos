// src/klog.go -- Kernel log in memory.
//
// Everything printed with serialPrint* is also kept here, because a
// machine without a serial port has no other record of it. The first
// klogBootSize bytes stay for good; later output goes to a ring, so
// that periodic messages cannot push out the boot log. Read with system
// call 39, see sysKlogHandler, and the shell's `dmesg`.
//
// Writers hold serialLock.

package main

const (
	klogBootSize = 24 * 1024
	klogRingSize = 8 * 1024 // power of two
)

var (
	klogBoot    [klogBootSize]byte
	klogBootLen uint32
	klogRing    [klogRingSize]byte
	klogRingPos uint32 // bytes ever written to the ring
)

//go:nosplit
func klogPutChar(c byte) {
	if c == '\r' {
		return
	}
	if klogBootLen < klogBootSize {
		klogBoot[klogBootLen] = c
		klogBootLen++
		return
	}
	klogRing[klogRingPos&(klogRingSize-1)] = c
	klogRingPos++
}

// klogLen returns the number of readable bytes: the boot part followed
// by what the ring still holds.
func klogLen() uint32 {
	n := klogRingPos
	if n > klogRingSize {
		n = klogRingSize
	}
	return klogBootLen + n
}

// klogAt returns byte i of the readable log, i < klogLen().
func klogAt(i uint32) byte {
	if i < klogBootLen {
		return klogBoot[i]
	}
	i -= klogBootLen
	if klogRingPos > klogRingSize {
		i += klogRingPos
	}
	return klogRing[i&(klogRingSize-1)]
}
