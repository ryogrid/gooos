// src/xhci.go -- xHCI host controller driver, polled.
//
// Sets up every controller, and runs commands, control transfers, and
// the interrupt endpoint of a keyboard. Nothing here uses interrupts:
// callers poll the event ring. Section numbers refer to the xHCI
// specification, revision 1.2.
//
// Runs only on CPU 0: first from main(), later from usbTask (usb.go).
//
// Design: impldoc/real_machine/03_usb_keyboard.md.

package main

const (
	xhciClass   = 0x0C0330
	maxXhci     = 4
	ringTRBs    = pageSize / 16
	xhciMaxPort = 64
)

// Operational registers, relative to op.
const (
	xhciUSBCMD   = 0x00
	xhciUSBSTS   = 0x04
	xhciPAGESIZE = 0x08
	xhciCRCR     = 0x18
	xhciDCBAAP   = 0x30
	xhciCONFIG   = 0x38
	xhciPORTSC   = 0x400
)

// PORTSC bits (5.4.8). Status-change bits are cleared by writing 1, and
// writing 1 to "enabled" disables the port.
const (
	portConnected    = 1 << 0
	portEnabled      = 1 << 1
	portReset        = 1 << 4
	portPower        = 1 << 9
	portConnectChg   = 1 << 17
	portResetChg     = 1 << 21
	portChangeBits   = 0x7F << 17
	portPreserveBits = 0x0E00C200 // power, indicator, wake enables
)

// TRB types (6.4.6).
const (
	trbNormal        = 1
	trbSetup         = 2
	trbData          = 3
	trbStatus        = 4
	trbLink          = 6
	trbEnableSlot    = 9
	trbDisableSlot   = 10
	trbAddressDevice = 11
	trbConfigureEP   = 12
	trbEvaluateCtx   = 13
	trbResetEP       = 14
	trbSetDequeue    = 16
	trbEvTransfer    = 32
	trbEvCommand     = 33
	trbEvPortChange  = 34
)

// Completion codes (6.4.5).
const (
	ccSuccess  = 1
	ccStall    = 6
	ccShortPkt = 13
	ccTimeout  = 255 // ours: no answer
)

// xhciRing is a producer ring: one page, the last TRB links back.
type xhciRing struct {
	base  uintptr
	index uintptr
	cycle uint32
}

type xhciController struct {
	pci      *PCIDevice
	op       uintptr
	runtime  uintptr
	doorbell uintptr
	ctxSize  uintptr // 32 or 64
	ports    int
	slots    uint32
	dcbaa    uintptr
	commands xhciRing

	events     uintptr // event ring page
	eventIndex uintptr
	eventCycle uint32

	// Result of the command in flight.
	cmdTRB  uintptr
	cmdCode uint8
	cmdSlot uint8

	portIsUSB2 [xhciMaxPort + 1]bool
	portDevice [xhciMaxPort + 1]*usbDevice
	portFailed [xhciMaxPort + 1]bool

	slotDevice [256]*usbDevice
}

var (
	xhciControllers [maxXhci]xhciController
	xhciCount       int
)

// xhciInitAll brings up every xHCI controller found by the PCI scan.
func xhciInitAll() {
	for i := 0; i < pciDeviceCount && xhciCount < maxXhci; i++ {
		d := &pciDevices[i]
		if d.Class != xhciClass {
			continue
		}
		c := &xhciControllers[xhciCount]
		*c = xhciController{pci: d}
		name := "xHCI " + utoa(uint64(d.Bus)) + ":" + utoa(uint64(d.Device)) +
			"." + utoa(uint64(d.Function))
		serialPrintln(name + ": starting")
		if reason := c.init(); reason != "" {
			serialPrintln(name + ": " + reason)
			continue
		}
		serialPrintln(name + ": " + utoa(uint64(c.ports)) + " ports, " +
			utoa(uint64(c.slots)) + " slots, context size " + utoa(uint64(c.ctxSize)))
		xhciCount++
	}
}

// waitReg polls a register until (value & mask) == want.
func waitReg(addr uintptr, mask, want uint32, us uint64) bool {
	deadline := tscDeadline(us)
	for mmioRead32(addr)&mask != want {
		if rdtsc() > deadline {
			return false
		}
		gooosPause()
	}
	return true
}

func mmioWritePtr(addr, val uintptr) {
	mmioWrite32(addr, uint32(val))
	mmioWrite32(addr+4, uint32(uint64(val)>>32))
}

// init takes the controller over and starts it (4.2). Returns "" or the
// reason why it cannot be used.
func (c *xhciController) init() string {
	addr, size := c.pci.memBAR(0)
	if addr == 0 {
		return "no register BAR"
	}
	if size > 1<<20 {
		size = 1 << 20
	}
	c.pci.enable()
	regs := mmioMap(addr, uintptr(size), mmioUncached)
	if regs == 0 {
		return "cannot map registers"
	}
	capLength := mmioRead32(regs)
	if capLength == 0xFFFFFFFF {
		return "registers do not answer"
	}
	params1 := mmioRead32(regs + 0x04)
	params2 := mmioRead32(regs + 0x08)
	capParams := mmioRead32(regs + 0x10)
	c.op = regs + uintptr(capLength&0xFF)
	c.doorbell = regs + uintptr(mmioRead32(regs+0x14)&^3)
	c.runtime = regs + uintptr(mmioRead32(regs+0x18)&^0x1F)
	c.slots = params1 & 0xFF
	c.ports = int(params1 >> 24)
	if c.ports > xhciMaxPort {
		c.ports = xhciMaxPort
	}
	c.ctxSize = 32
	if capParams&4 != 0 {
		c.ctxSize = 64
	}

	c.extendedCapabilities(regs, uintptr(capParams>>16)*4, uintptr(size))

	// Halt, then reset.
	cmd := mmioRead32(c.op + xhciUSBCMD)
	mmioWrite32(c.op+xhciUSBCMD, cmd&^1)
	if !waitReg(c.op+xhciUSBSTS, 1, 1, 100000) {
		return "does not halt"
	}
	mmioWrite32(c.op+xhciUSBCMD, 2)
	udelay(1000)
	if !waitReg(c.op+xhciUSBCMD, 2, 0, 1000000) ||
		!waitReg(c.op+xhciUSBSTS, 1<<11, 0, 1000000) {
		return "does not finish reset"
	}
	if mmioRead32(c.op+xhciPAGESIZE)&1 == 0 {
		return "does not support 4 KiB pages"
	}

	// Device context array, with the scratchpad buffers in entry 0.
	mmioWrite32(c.op+xhciCONFIG, c.slots)
	c.dcbaa = allocPage()
	if n := uintptr(params2>>27&0x1F | params2>>16&0x3E0); n > 0 {
		array := allocPagesContig(int((n*8 + pageSize - 1) / pageSize))
		for i := uintptr(0); i < n; i++ {
			mmioWrite64(array+i*8, uint64(allocPage()))
		}
		mmioWrite64(c.dcbaa, uint64(array))
	}
	mmioWritePtr(c.op+xhciDCBAAP, c.dcbaa)

	// Command ring.
	c.commands.init()
	mmioWritePtr(c.op+xhciCRCR, c.commands.base|1)

	// Event ring: one segment, interrupter 0, interrupts off.
	c.events = allocPage()
	c.eventIndex = 0
	c.eventCycle = 1
	segments := allocPage()
	mmioWrite64(segments, uint64(c.events))
	mmioWrite32(segments+8, ringTRBs)
	intr := c.runtime + 0x20
	mmioWrite32(intr, 0)
	mmioWrite32(intr+0x08, 1)
	mmioWritePtr(intr+0x18, c.events)
	memFence()
	mmioWritePtr(intr+0x10, segments)

	mmioWrite32(c.op+xhciUSBCMD, 1)
	if !waitReg(c.op+xhciUSBSTS, 1, 0, 100000) {
		return "does not run"
	}

	for port := 1; port <= c.ports; port++ {
		status := c.portStatus(port)
		if status&portPower == 0 {
			c.portWrite(port, portPower)
		}
	}
	return ""
}

// extendedCapabilities walks the list at offset (7): takes the
// controller from the firmware, and learns which ports are USB 2.
func (c *xhciController) extendedCapabilities(regs, offset, size uintptr) {
	known := false
	for i := 0; i < 64 && offset != 0 && offset+16 <= size; i++ {
		header := mmioRead32(regs + offset)
		switch header & 0xFF {
		case 1: // USB legacy support
			if header&(1<<16) != 0 {
				mmioWrite32(regs+offset, header|1<<24)
				if !waitReg(regs+offset, 1<<16, 0, 1000000) {
					serialPrintln("xHCI: firmware keeps the controller, taking it")
					mmioWrite32(regs+offset, header&^(1<<16)|1<<24)
				}
			}
			// SMI sources off (enables are bits 0, 4, 13-15), pending
			// ones cleared (bits 29-31, write 1 to clear).
			control := mmioRead32(regs + offset + 4)
			mmioWrite32(regs+offset+4, control&^0xE011|7<<29)
		case 2: // supported protocol
			if header>>24 == 2 {
				known = true
				ports := mmioRead32(regs + offset + 8)
				first, n := int(ports&0xFF), int(ports>>8&0xFF)
				for p := first; p < first+n; p++ {
					if p >= 1 && p <= xhciMaxPort {
						c.portIsUSB2[p] = true
					}
				}
			}
		}
		next := uintptr(header>>8&0xFF) * 4
		if next == 0 {
			break
		}
		offset += next
	}
	if !known {
		for p := range c.portIsUSB2 {
			c.portIsUSB2[p] = true
		}
	}
}

func (c *xhciController) portReg(port int) uintptr {
	return c.op + xhciPORTSC + uintptr(port-1)*16
}

func (c *xhciController) portStatus(port int) uint32 {
	return mmioRead32(c.portReg(port))
}

// portWrite sets bits in PORTSC without changing the others by accident.
func (c *xhciController) portWrite(port int, bits uint32) {
	status := c.portStatus(port)
	mmioWrite32(c.portReg(port), status&portPreserveBits|bits)
}

// ---- rings ----

func (r *xhciRing) init() {
	r.base = allocPage()
	r.index = 0
	r.cycle = 1
}

// reset empties the ring after its endpoint was stopped, keeping the
// enqueue position.
func (r *xhciRing) dequeuePointer() uint64 {
	return uint64(r.base+r.index*16) | uint64(r.cycle)
}

// push appends one TRB and returns its address. The cycle bit goes in
// last, which hands the TRB to the controller.
func (r *xhciRing) push(param uint64, status, control uint32) uintptr {
	trb := r.base + r.index*16
	mmioWrite64(trb, param)
	mmioWrite32(trb+8, status)
	memFence()
	mmioWrite32(trb+12, control|r.cycle)
	r.index++
	if r.index == ringTRBs-1 {
		link := r.base + r.index*16
		mmioWrite64(link, uint64(r.base))
		mmioWrite32(link+8, 0)
		memFence()
		mmioWrite32(link+12, trbLink<<10|2|r.cycle) // 2: toggle cycle
		r.index = 0
		r.cycle ^= 1
	}
	memFence()
	return trb
}

func (c *xhciController) ring(slot, target uint8) {
	memFence()
	mmioWrite32(c.doorbell+uintptr(slot)*4, uint32(target))
}

// ---- events ----

// poll handles all events that have arrived.
func (c *xhciController) poll() {
	n := 0
	for {
		trb := c.events + c.eventIndex*16
		control := mmioRead32(trb + 12)
		if control&1 != c.eventCycle {
			break
		}
		memFence()
		c.event(memRead64(trb), mmioRead32(trb+8), control)
		n++
		c.eventIndex++
		if c.eventIndex == ringTRBs {
			c.eventIndex = 0
			c.eventCycle ^= 1
		}
	}
	if n > 0 {
		// Bit 3 clears "event handler busy".
		mmioWritePtr(c.runtime+0x20+0x18, c.events+c.eventIndex*16|8)
	}
}

func (c *xhciController) event(param uint64, status, control uint32) {
	code := uint8(status >> 24)
	slot := uint8(control >> 24)
	switch control >> 10 & 0x3F {
	case trbEvCommand:
		if uintptr(param) == c.cmdTRB {
			c.cmdTRB = 0
			c.cmdCode = code
			c.cmdSlot = slot
		}
	case trbEvTransfer:
		if d := c.slotDevice[slot]; d != nil {
			d.transferEvent(uint8(control>>16&0x1F), uintptr(param), code, status&0xFFFFFF)
		}
	}
	// Port changes need nothing here, usbTask reads the port registers.
}

// command runs one command and returns its completion code and slot.
func (c *xhciController) command(param uint64, control uint32) (code, slot uint8) {
	c.cmdTRB = c.commands.push(param, 0, control)
	c.ring(0, 0)
	deadline := tscDeadline(1000000)
	for c.cmdTRB != 0 {
		c.poll()
		if rdtsc() > deadline {
			c.cmdTRB = 0
			return ccTimeout, 0
		}
		usbPause()
	}
	return c.cmdCode, c.cmdSlot
}
