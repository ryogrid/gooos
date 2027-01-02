// src/pci.go -- PCI bus scan and configuration space helpers.
//
// Uses legacy I/O-port configuration space (x86 mechanism #1): write a
// 32-bit address word to port 0xCF8, then read/write the 32-bit data
// word at 0xCFC. That reaches the first 256 bytes of every function,
// which is all the drivers need.
//
// pciInit records every function in pciDevices and sets up the one the
// e1000 driver uses (Intel 8086:100E). See
// impldoc/net_pci_e1000_driver.md §2 and
// impldoc/real_machine/01_boot_and_platform.md section 8.

package main

// outl writes a 32-bit value to an I/O port. Implemented in stubs.S.
//
//go:linkname outl outl
func outl(port uint16, val uint32)

// inl reads a 32-bit value from an I/O port. Implemented in stubs.S.
//
//go:linkname inl inl
func inl(port uint16) uint32

// PCI configuration mechanism #1 ports.
const (
	pciConfigAddr = uint16(0xCF8)
	pciConfigData = uint16(0xCFC)
)

// PCI config space offsets (all dword-aligned).
const (
	pciOffVendorID = uint8(0x00) // low 16 bits
	pciOffDeviceID = uint8(0x00) // high 16 bits of the same dword
	pciOffCommand  = uint8(0x04) // low 16 bits
	pciOffStatus   = uint8(0x04) // high 16 bits
	pciOffHdrType  = uint8(0x0C) // byte at +2
	pciOffClassRev = uint8(0x08) // class code 31:8, revision 7:0
	pciOffBAR0     = uint8(0x10)
	pciOffCapPtr   = uint8(0x34) // low 8 bits
	pciOffIntLine  = uint8(0x3C) // low 8 bits
)

// PCI Command register bits.
const (
	pciCmdIOSpace   = uint16(1 << 0)
	pciCmdMemSpace  = uint16(1 << 1)
	pciCmdBusMaster = uint16(1 << 2)
	pciCmdIntxOff   = uint16(1 << 10)
)

// Capability IDs.
const (
	pciCapPower   = 0x01
	pciCapExpress = 0x10
)

// Intel e1000 (82540EM) identifiers.
const (
	e1000VendorID = uint16(0x8086)
	e1000DeviceID = uint16(0x100E)
)

// PCIDevice describes a located PCI function. Class is the 24-bit class
// code: base class, subclass, programming interface.
type PCIDevice struct {
	Bus, Device, Function uint8
	VendorID, DeviceID    uint16
	Class                 uint32
	Revision              uint8
	BAR0                  uint32
	IRQLine               uint8
}

var (
	e1000PCI   PCIDevice
	e1000Found bool

	pciDevices     [96]PCIDevice
	pciDeviceCount int
)

// pciConfigAddress composes a mechanism-#1 address word.
//
//go:nosplit
func pciConfigAddress(bus, device, function, offset uint8) uint32 {
	// Register number must be dword-aligned.
	return uint32(1)<<31 |
		uint32(bus)<<16 |
		uint32(device&0x1F)<<11 |
		uint32(function&0x07)<<8 |
		uint32(offset&0xFC)
}

// pciConfigRead32 reads a 32-bit dword from PCI config space. `offset`
// should be 4-byte aligned; the lower 2 bits are masked off.
func pciConfigRead32(bus, device, function, offset uint8) uint32 {
	outl(pciConfigAddr, pciConfigAddress(bus, device, function, offset))
	return inl(pciConfigData)
}

// pciConfigWrite32 writes a 32-bit dword to PCI config space.
func pciConfigWrite32(bus, device, function, offset uint8, val uint32) {
	outl(pciConfigAddr, pciConfigAddress(bus, device, function, offset))
	outl(pciConfigData, val)
}

// pciInit scans all PCI buses, records every function found, and sets up
// the first Intel e1000 NIC. Logs to serial.
//
// Safe to call before SMP is active. No locking needed (single caller).
func pciInit() {
	serialPrintln("PCI: scanning")
	for bus := 0; bus < 256; bus++ {
		for dev := 0; dev < 32; dev++ {
			for fn := 0; fn < 8; fn++ {
				if !pciProbe(uint8(bus), uint8(dev), uint8(fn)) && fn == 0 {
					break
				}
				if fn == 0 {
					// Single-function device: bit 7 of the header
					// type is clear.
					header := pciConfigRead32(uint8(bus), uint8(dev), 0, pciOffHdrType)
					if header>>16&0x80 == 0 {
						break
					}
				}
			}
		}
	}

	if !e1000Found {
		serialPrintln("PCI: no e1000 NIC found")
	}
}

// pciProbe records the function at bus:dev.fn. Returns false if there
// is none.
func pciProbe(bus, dev, fn uint8) bool {
	id := pciConfigRead32(bus, dev, fn, pciOffVendorID)
	vendor, device := uint16(id), uint16(id>>16)
	if vendor == 0xFFFF {
		return false
	}
	class := pciConfigRead32(bus, dev, fn, pciOffClassRev)
	serialPrintln("PCI: " + utoa(uint64(bus)) + ":" + utoa(uint64(dev)) + "." +
		utoa(uint64(fn)) + " id=0x" + hextoa(uint64(vendor)<<16|uint64(device)) +
		" class=0x" + hextoa(uint64(class>>8)) + " rev=0x" + hextoa(uint64(class&0xFF)))
	if pciDeviceCount < len(pciDevices) {
		pciDevices[pciDeviceCount] = PCIDevice{
			Bus: bus, Device: dev, Function: fn,
			VendorID: vendor, DeviceID: device,
			Class: class >> 8, Revision: uint8(class),
		}
		pciDeviceCount++
	}
	if vendor == e1000VendorID && device == e1000DeviceID && !e1000Found {
		pciRecordE1000(bus, dev, fn, vendor, device)
	}
	return true
}

func (d *PCIDevice) read(offset uint8) uint32 {
	return pciConfigRead32(d.Bus, d.Device, d.Function, offset)
}

func (d *PCIDevice) write(offset uint8, val uint32) {
	pciConfigWrite32(d.Bus, d.Device, d.Function, offset, val)
}

// memBAR returns the address and size of the memory BAR at the given
// index (0-5), which may be 64 bits wide, or 0, 0 if it is not a memory
// BAR or has no address.
func (d *PCIDevice) memBAR(index uint8) (addr, size uint64) {
	off := pciOffBAR0 + index*4
	lo := d.read(off)
	if lo&1 != 0 {
		return 0, 0
	}
	wide := lo>>1&3 == 2
	hi := uint32(0)
	if wide {
		hi = d.read(off + 4)
	}
	addr = uint64(hi)<<32 | uint64(lo&^0xF)

	// Size: the address bits that do not stick. Decoding is off
	// meanwhile.
	cmd := d.read(pciOffCommand) & 0xFFFF
	d.write(pciOffCommand, cmd&^uint32(pciCmdMemSpace))
	d.write(off, 0xFFFFFFFF)
	mask := uint64(0xFFFFFFFF)<<32 | uint64(d.read(off)&^0xF)
	if wide {
		d.write(off+4, 0xFFFFFFFF)
		mask = uint64(d.read(off+4))<<32 | mask&0xFFFFFFFF
		d.write(off+4, hi)
	}
	d.write(off, lo)
	d.write(pciOffCommand, cmd)
	if addr == 0 {
		return 0, 0
	}
	return addr, ^mask + 1
}

// capability returns the offset of a capability in configuration space,
// or 0.
func (d *PCIDevice) capability(id uint8) uint8 {
	if d.read(pciOffStatus)>>16&0x10 == 0 {
		return 0
	}
	ptr := uint8(d.read(pciOffCapPtr)) &^ 3
	for i := 0; i < 48 && ptr >= 0x40; i++ {
		header := d.read(ptr)
		if uint8(header) == id {
			return ptr
		}
		ptr = uint8(header>>8) &^ 3
	}
	return 0
}

// enableBridges turns on memory decoding and bus mastering in every
// bridge above this function. Firmware does that only for devices it
// used itself.
func (d *PCIDevice) enableBridges() {
	for i := 0; i < pciDeviceCount; i++ {
		b := &pciDevices[i]
		if b.Class>>8 != 0x0604 {
			continue
		}
		buses := b.read(0x18) // primary, secondary, subordinate
		if d.Bus < uint8(buses>>8) || d.Bus > uint8(buses>>16) {
			continue
		}
		cmd := b.read(pciOffCommand) & 0xFFFF
		want := cmd | uint32(pciCmdMemSpace|pciCmdBusMaster)
		if cmd != want {
			b.write(pciOffCommand, want)
		}
	}
}

// enable brings a function to full power, turns off link power
// management, and turns on memory space and bus mastering. Legacy
// interrupts are off: these drivers poll.
func (d *PCIDevice) enable() {
	d.enableBridges()
	if pm := d.capability(pciCapPower); pm != 0 {
		if state := d.read(pm + 4); state&3 != 0 {
			d.write(pm+4, state&^3)
			udelay(10000)
		}
	}
	if pcie := d.capability(pciCapExpress); pcie != 0 {
		// Link Control: ASPM (1:0) and clock power management (8).
		// The upper half is Link Status, whose set bits would be
		// cleared by writing them back.
		control := d.read(pcie+0x10) & 0xFFFF
		d.write(pcie+0x10, control&^0x103)
	}
	cmd := d.read(pciOffCommand) & 0xFFFF
	cmd |= uint32(pciCmdMemSpace | pciCmdBusMaster | pciCmdIntxOff)
	d.write(pciOffCommand, cmd)
}

// pciRecordE1000 captures the device coordinates, enables Memory Space
// + Bus Master, and verifies BAR0 is MMIO.
func pciRecordE1000(bus, dev, fn uint8, vendor, device uint16) {
	bar0 := pciConfigRead32(bus, dev, fn, pciOffBAR0)
	intDword := pciConfigRead32(bus, dev, fn, pciOffIntLine)
	irqLine := uint8(intDword & 0xFF)

	// BAR0 bit 0 = 0 for memory-mapped, 1 for I/O space.
	if bar0&0x1 != 0 {
		serialPrintln("PCI: e1000 BAR0 is I/O space — unsupported")
		return
	}
	// Mask off the low 4 memory-BAR info bits to get the base.
	bar0Base := bar0 &^ uint32(0xF)

	// Enable Memory Space (bit 1) + Bus Master (bit 2) in Command.
	cmdDword := pciConfigRead32(bus, dev, fn, pciOffCommand)
	cmd := uint16(cmdDword & 0xFFFF)
	cmd |= pciCmdMemSpace | pciCmdBusMaster
	cmdDword = (cmdDword &^ 0xFFFF) | uint32(cmd)
	pciConfigWrite32(bus, dev, fn, pciOffCommand, cmdDword)

	e1000PCI = PCIDevice{
		Bus: bus, Device: dev, Function: fn,
		VendorID: vendor, DeviceID: device,
		BAR0:    bar0Base,
		IRQLine: irqLine,
	}
	e1000Found = true

	serialPrintln("PCI: found e1000 at " + utoa(uint64(bus)) + ":" +
		utoa(uint64(dev)) + "." + utoa(uint64(fn)) +
		" BAR0=0x" + hextoa(uint64(bar0Base)) +
		" IRQ=" + utoa(uint64(irqLine)))
}
