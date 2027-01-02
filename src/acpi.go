// src/acpi.go -- Static ACPI tables: CPU count, PM timer, HPET.
//
// The RSDP comes from the boot information (UEFI) or from the BIOS
// areas. Tables may be anywhere in physical memory; those outside the
// identity map are read through the MMIO window.
//
// Design: impldoc/real_machine/01_boot_and_platform.md section 5.

package main

import "unsafe"

var (
	acpiMADT uintptr // "APIC", 0 if missing
	acpiFADT uintptr // "FACP"
	acpiHPET uintptr // "HPET"
)

// acpiInit locates the tables the kernel uses. Runs once on the BSP,
// after mmioInit.
func acpiInit() {
	rsdp := bootRSDP
	if rsdp == 0 {
		rsdp = findRSDP()
	}
	if rsdp == 0 {
		serialPrintln("ACPI: no RSDP")
		return
	}

	// Revision 2 added the XSDT with 64-bit pointers.
	root, width := uint64(memRead32(rsdp+16)), uintptr(4)
	if memRead8(rsdp+15) >= 2 && memRead64(rsdp+24) != 0 {
		root, width = memRead64(rsdp+24), 8
	}
	table := acpiMapTable(root)
	if table == 0 {
		serialPrintln("ACPI: root table unusable at 0x" + hextoa(root))
		return
	}
	n := (uintptr(memRead32(table+4)) - 36) / width
	for i := uintptr(0); i < n; i++ {
		phys := uint64(0)
		if width == 8 {
			phys = memRead64(table + 36 + i*8)
		} else {
			phys = uint64(memRead32(table + 36 + i*4))
		}
		switch acpiSignature(phys) {
		case 0x43495041: // "APIC"
			acpiMADT = acpiMapTable(phys)
		case 0x50434146: // "FACP"
			acpiFADT = acpiMapTable(phys)
		case 0x54455048: // "HPET"
			acpiHPET = acpiMapTable(phys)
		}
	}
	serialPrintln("ACPI: " + utoa(uint64(n)) + " tables, entry size " + utoa(uint64(width)))
}

// acpiSignature reads the first four bytes of the table at phys.
func acpiSignature(phys uint64) uint32 {
	if phys == 0 {
		return 0
	}
	addr := physMap(phys, 4)
	if addr == 0 {
		return 0
	}
	return memRead32(addr)
}

// acpiMapTable returns the address of the whole table at phys, or 0 if
// its length or checksum is wrong.
func acpiMapTable(phys uint64) uintptr {
	if phys == 0 {
		return 0
	}
	addr := physMap(phys, 36)
	if addr == 0 {
		return 0
	}
	length := uintptr(memRead32(addr + 4))
	if length < 36 || length > 1<<20 {
		return 0
	}
	if addr = physMap(phys, length); addr == 0 {
		return 0
	}
	sum := byte(0)
	for i := uintptr(0); i < length; i++ {
		sum += memRead8(addr + i)
	}
	if sum != 0 {
		serialPrintln("ACPI: bad checksum in table at 0x" + hextoa(phys))
		return 0
	}
	return addr
}

// acpiPMTimerPort returns the I/O port of the 3.579545 MHz PM timer, or
// 0 if there is none or it is not in I/O space.
func acpiPMTimerPort() uint16 {
	if acpiFADT == 0 || memRead32(acpiFADT+4) < 80 {
		return 0
	}
	port := memRead32(acpiFADT + 76)
	if port == 0 || port > 0xFFFF {
		return 0
	}
	return uint16(port)
}

// acpiCountAPs returns the number of enabled CPUs in the MADT other
// than the one with bspAPICID, or 0 without a MADT.
func acpiCountAPs(bspAPICID uint32) int {
	if acpiMADT == 0 {
		return 0
	}
	length := uintptr(memRead32(acpiMADT + 4))
	count := 0
	for off := uintptr(44); off+2 <= length; {
		entry := acpiMADT + off
		size := uintptr(memRead8(entry + 1))
		if size < 2 || off+size > length {
			break
		}
		switch memRead8(entry) {
		case 0: // processor local APIC: id at 3, flags at 4
			if size >= 8 && memRead32(entry+4)&1 != 0 &&
				uint32(memRead8(entry+3)) != bspAPICID {
				count++
			}
		case 9: // processor local x2APIC: id at 4, flags at 8
			if size >= 16 && memRead32(entry+8)&1 != 0 &&
				memRead32(entry+4) != bspAPICID {
				count++
			}
		case 1: // IOAPIC: address at 4
			if size >= 12 && ioapicBase == 0 {
				ioapicBase = uintptr(memRead32(entry + 4))
			}
		}
		off += size
	}
	return count
}

// findRSDP searches standard BIOS memory areas for the ACPI RSDP
// signature "RSD PTR " (8 bytes, 16-byte aligned).
func findRSDP() uintptr {
	// Search main BIOS ROM area: 0xE0000 - 0xFFFFF.
	for addr := uintptr(0xE0000); addr < 0x100000; addr += 16 {
		if matchRSDP(addr) {
			return addr
		}
	}
	// Search EBDA (segment address at BDA 0x040E).
	ebdaSeg := *(*uint16)(unsafe.Pointer(uintptr(0x040E)))
	ebdaBase := uintptr(ebdaSeg) << 4
	if ebdaBase > 0 && ebdaBase < 0xA0000 {
		limit := ebdaBase + 1024
		for addr := ebdaBase; addr < limit; addr += 16 {
			if matchRSDP(addr) {
				return addr
			}
		}
	}
	return 0
}

// matchRSDP checks whether the 8-byte signature at addr is "RSD PTR ".
func matchRSDP(addr uintptr) bool {
	p := (*[8]byte)(unsafe.Pointer(addr))
	return p[0] == 'R' && p[1] == 'S' && p[2] == 'D' && p[3] == ' ' &&
		p[4] == 'P' && p[5] == 'T' && p[6] == 'R' && p[7] == ' '
}
