// src/usb.go -- USB devices: enumeration, hubs, and the polling task.
//
// Design: impldoc/real_machine/03_usb_keyboard.md. Specification
// references are to USB 2.0.

package main

// Standard requests (table 9-4) and hub class requests (table 11-16).
const (
	usbGetStatus     = 0
	usbClearFeature  = 1
	usbSetFeature    = 3
	usbGetDescriptor = 6
	usbSetConfig     = 9

	usbDescDevice    = 1
	usbDescConfig    = 2
	usbDescInterface = 4
	usbDescEndpoint  = 5
	usbDescHub       = 0x29

	hubPortReset      = 4
	hubPortPower      = 8
	hubPortConnectChg = 16
	hubPortResetChg   = 20
)

// Speeds as in the xHCI slot context.
const (
	usbFull = 1
	usbLow  = 2
	usbHigh = 3
)

const (
	usbMaxDevices  = 32
	usbMaxHubPorts = 15
	usbMaxDepth    = 5
)

type usbDevice struct {
	used  bool
	c     *xhciController
	slot  uint8
	speed uint8

	// Where it is plugged in. port is a root port if parent is nil.
	parent   *usbDevice
	port     int
	rootPort int
	route    uint32
	depth    int
	ttSlot   uint8 // transaction translator: nearest high-speed hub
	ttPort   uint8

	inputCtx  uintptr
	deviceCtx uintptr
	buffer    uintptr // one page for control transfer data
	ep0       xhciRing
	ep0Size   uint32
	ep0TRB    uintptr // status stage of the transfer in flight
	ep0Code   uint8

	vendor, product uint16

	hubPorts  int
	hubDevice [usbMaxHubPorts + 1]*usbDevice
	hubFailed [usbMaxHubPorts + 1]bool
	kbd       usbKeyboard
}

var (
	usbDevices    [usbMaxDevices]usbDevice
	usbKeyboards  int // plugged in now
	usbTaskRuns   bool
	usbScanBudget uint64 // TSC value at which the boot-time scan stops
)

// usbInit starts the controllers and looks for a keyboard once, so that
// the first prompt can already report it.
func usbInit() {
	if optNoUSB {
		serialPrintln("USB: off (nousb)")
		return
	}
	xhciInitAll()
	if xhciCount == 0 {
		serialPrintln("USB: no xHCI controller")
		return
	}
	udelay(200000) // connections settle
	usbScanBudget = tscDeadline(4000000)
	usbScanPorts()
	serialPrintln("USB: " + utoa(uint64(xhciCount)) + " controllers, " +
		utoa(uint64(usbKeyboards)) + " keyboards")
}

// usbTask is the kernel thread that keeps USB going after boot: events
// and key repeat every tick, ports every tenth tick.
func usbTask() {
	usbTaskRuns = true
	usbScanBudget = 0
	for n := 0; ; n++ {
		for i := 0; i < xhciCount; i++ {
			xhciControllers[i].poll()
		}
		for i := range usbDevices {
			if d := &usbDevices[i]; d.used && d.kbd.endpoint != 0 {
				d.keyboardTick()
			}
		}
		if n%10 == 0 {
			usbScanPorts()
		}
		kschedTimedPark(1)
	}
}

// usbPause is the body of every polling loop.
func usbPause() {
	if usbTaskRuns {
		kschedYield()
	} else {
		gooosPause()
	}
}

// usbDelay waits at least ms milliseconds and lets other threads run.
func usbDelay(ms uint64) {
	if !usbTaskRuns {
		udelay(ms * 1000)
		return
	}
	deadline := tscDeadline(ms * 1000)
	for rdtsc() < deadline {
		kschedTimedPark(1)
	}
}

func usbBudgetLeft() bool {
	return usbScanBudget == 0 || rdtsc() < usbScanBudget
}

// ---- ports ----

// usbScanPorts handles everything that was plugged in or out.
func usbScanPorts() {
	for i := 0; i < xhciCount; i++ {
		c := &xhciControllers[i]
		for port := 1; port <= c.ports; port++ {
			if c.portIsUSB2[port] {
				c.checkPort(port)
			}
		}
	}
	// Hubs found on the way are appended to the table, or fill a gap
	// and are handled by the next scan.
	for i := range usbDevices {
		if d := &usbDevices[i]; d.used && d.hubPorts > 0 {
			d.checkHub()
		}
	}
}

func (c *xhciController) checkPort(port int) {
	status := c.portStatus(port)
	if status&portConnectChg != 0 {
		c.portWrite(port, portConnectChg)
		c.portFailed[port] = false
		if d := c.portDevice[port]; d != nil {
			d.remove()
		}
	}
	if status&portConnected == 0 {
		if d := c.portDevice[port]; d != nil {
			d.remove()
		}
		return
	}
	if c.portDevice[port] != nil || c.portFailed[port] || !usbBudgetLeft() {
		return
	}

	usbDelay(100) // debounce (7.1.7.3)
	for try := 0; try < 3; try++ {
		speed := c.resetPort(port)
		if speed == 0 {
			continue
		}
		if speed > usbHigh {
			break
		}
		if d := usbNewDevice(c, nil, port, speed); d != nil {
			if d.enumerate(try) {
				return
			}
			d.remove()
		}
	}
	c.portFailed[port] = true
	serialPrintln("USB: device on root port " + utoa(uint64(port)) + " does not work")
}

// resetPort resets a root port and returns the speed of the device, or 0.
func (c *xhciController) resetPort(port int) uint8 {
	c.portWrite(port, portChangeBits)
	c.portWrite(port, portReset)
	if !waitReg(c.portReg(port), portResetChg, portResetChg, 500000) {
		return 0
	}
	c.portWrite(port, portResetChg)
	usbDelay(20)
	status := c.portStatus(port)
	if status&(portEnabled|portConnected) != portEnabled|portConnected {
		return 0
	}
	return uint8(status >> 10 & 0xF)
}

func (d *usbDevice) hubPortStatus(port int) (status, change uint16, ok bool) {
	if d.control(0xA3, usbGetStatus, 0, uint16(port), 4) != ccSuccess {
		return 0, 0, false
	}
	return memRead16(d.buffer), memRead16(d.buffer + 2), true
}

// checkHub does for the ports of a hub what checkPort does for a root
// port.
func (d *usbDevice) checkHub() {
	for port := 1; port <= d.hubPorts; port++ {
		status, change, ok := d.hubPortStatus(port)
		if !ok {
			return
		}
		if change&1 != 0 {
			d.control(0x23, usbClearFeature, hubPortConnectChg, uint16(port), 0)
			d.hubFailed[port] = false
			if child := d.hubDevice[port]; child != nil {
				child.remove()
			}
		}
		if status&1 == 0 {
			if child := d.hubDevice[port]; child != nil {
				child.remove()
			}
			continue
		}
		if d.hubDevice[port] != nil || d.hubFailed[port] || !usbBudgetLeft() {
			continue
		}
		usbDelay(100)
		if !d.attachHubPort(port) {
			d.hubFailed[port] = true
			serialPrintln("USB: device on hub port " + utoa(uint64(port)) + " does not work")
		}
	}
}

func (d *usbDevice) attachHubPort(port int) bool {
	for try := 0; try < 3; try++ {
		speed := d.resetHubPort(port)
		if speed == 0 {
			continue
		}
		child := usbNewDevice(d.c, d, port, speed)
		if child == nil {
			return false
		}
		if child.enumerate(try) {
			return true
		}
		child.remove()
	}
	return false
}

func (d *usbDevice) resetHubPort(port int) uint8 {
	d.control(0x23, usbSetFeature, hubPortReset, uint16(port), 0)
	for i := 0; i < 25; i++ {
		usbDelay(20)
		status, change, ok := d.hubPortStatus(port)
		if !ok {
			return 0
		}
		if change&(1<<4) == 0 {
			continue
		}
		d.control(0x23, usbClearFeature, hubPortResetChg, uint16(port), 0)
		if status&3 != 3 { // connected and enabled
			return 0
		}
		usbDelay(20)
		switch {
		case status&(1<<9) != 0:
			return usbLow
		case status&(1<<10) != 0:
			return usbHigh
		}
		return usbFull
	}
	return 0
}

// ---- devices ----

// usbNewDevice takes a table entry for a device that was just reset.
func usbNewDevice(c *xhciController, parent *usbDevice, port int, speed uint8) *usbDevice {
	for i := range usbDevices {
		d := &usbDevices[i]
		if d.used {
			continue
		}
		*d = usbDevice{used: true, c: c, speed: speed, parent: parent, port: port}
		if parent == nil {
			d.rootPort = port
			c.portDevice[port] = d
			return d
		}
		d.rootPort = parent.rootPort
		d.depth = parent.depth + 1
		d.route = parent.route | uint32(port)<<(4*uint(parent.depth))
		if speed != usbHigh {
			if parent.speed == usbHigh {
				d.ttSlot, d.ttPort = parent.slot, uint8(port)
			} else {
				d.ttSlot, d.ttPort = parent.ttSlot, parent.ttPort
			}
		}
		parent.hubDevice[port] = d
		return d
	}
	serialPrintln("USB: too many devices")
	return nil
}

// remove forgets a device and everything behind it.
func (d *usbDevice) remove() {
	for port := 1; port <= d.hubPorts; port++ {
		if child := d.hubDevice[port]; child != nil {
			child.remove()
		}
	}
	if d.kbd.endpoint != 0 {
		d.keyboardGone()
	}
	if d.slot != 0 {
		d.c.command(0, trbDisableSlot<<10|uint32(d.slot)<<24)
		d.c.slotDevice[d.slot] = nil
		mmioWrite64(d.c.dcbaa+uintptr(d.slot)*8, 0)
	}
	freePage(d.inputCtx)
	freePage(d.deviceCtx)
	freePage(d.buffer)
	freePage(d.ep0.base)
	freePage(d.kbd.ring.base)
	if d.parent != nil {
		d.parent.hubDevice[d.port] = nil
	} else {
		d.c.portDevice[d.port] = nil
	}
	d.used = false
}

// enumerate gives a freshly reset device an address and finds out what it
// is. On odd tries it reads the first descriptor before the device gets
// its address, which some devices insist on.
func (d *usbDevice) enumerate(try int) bool {
	c := d.c
	code, slot := c.command(0, trbEnableSlot<<10)
	if code != ccSuccess || slot == 0 {
		return d.fail("no slot", code)
	}
	d.slot = slot
	d.inputCtx = allocPage()
	d.deviceCtx = allocPage()
	d.buffer = allocPage()
	d.ep0.init()
	c.slotDevice[slot] = d
	mmioWrite64(c.dcbaa+uintptr(slot)*8, uint64(d.deviceCtx))

	d.ep0Size = 8
	if d.speed == usbHigh {
		d.ep0Size = 64
	}
	slotCtx := d.inputCtx + c.ctxSize
	mmioWrite32(d.inputCtx+4, 3) // add slot and endpoint 0
	mmioWrite32(slotCtx, d.route|uint32(d.speed)<<20|1<<27)
	mmioWrite32(slotCtx+4, uint32(d.rootPort)<<16)
	mmioWrite32(slotCtx+8, uint32(d.ttSlot)|uint32(d.ttPort)<<8)
	d.writeEP0Context()

	address := uint32(trbAddressDevice<<10) | uint32(slot)<<24
	if try&1 != 0 {
		code, _ = c.command(uint64(d.inputCtx), address|1<<9) // no SET_ADDRESS yet
		if code != ccSuccess {
			return d.fail("no address", code)
		}
		d.getDescriptor(usbDescDevice, 8)
	}
	if code, _ = c.command(uint64(d.inputCtx), address); code != ccSuccess {
		return d.fail("no address", code)
	}
	usbDelay(10)

	if code = d.getDescriptor(usbDescDevice, 8); code != ccSuccess {
		return d.fail("no device descriptor", code)
	}
	if size := uint32(memRead8(d.buffer + 7)); size >= 8 && size <= 64 && size != d.ep0Size {
		d.ep0Size = size
		mmioWrite32(d.inputCtx+4, 2)
		d.writeEP0Context()
		c.command(uint64(d.inputCtx), trbEvaluateCtx<<10|uint32(slot)<<24)
	}
	if code = d.getDescriptor(usbDescDevice, 18); code != ccSuccess {
		return d.fail("no device descriptor", code)
	}
	class := memRead8(d.buffer + 4)
	d.vendor = memRead16(d.buffer + 8)
	d.product = memRead16(d.buffer + 10)

	if code = d.getDescriptor(usbDescConfig, 9); code != ccSuccess {
		return d.fail("no configuration", code)
	}
	total := memRead16(d.buffer + 2)
	if total > pageSize {
		total = pageSize
	}
	if code = d.getDescriptor(usbDescConfig, total); code != ccSuccess {
		return d.fail("no configuration", code)
	}

	what := "class " + utoa(uint64(class))
	if class == 9 {
		what = "hub"
		if !d.startHub(memRead8(d.buffer + 5)) {
			return d.fail("hub", d.ep0Code)
		}
	} else if d.findKeyboard(uintptr(total)) {
		what = "keyboard"
		if !d.startKeyboard() {
			return d.fail("keyboard", d.ep0Code)
		}
	}
	serialPrintln("USB: " + d.name() + " " + what)
	return true
}

func (d *usbDevice) fail(what string, code uint8) bool {
	serialPrintln("USB: " + d.name() + " failed: " + what + ", code " + utoa(uint64(code)))
	return false
}

// name describes a device for the log: place, speed, IDs.
func (d *usbDevice) name() string {
	s := "port " + utoa(uint64(d.rootPort))
	for i := 0; i < d.depth; i++ {
		s += "." + utoa(uint64(d.route>>(4*uint(i))&0xF))
	}
	switch d.speed {
	case usbLow:
		s += " low-speed"
	case usbFull:
		s += " full-speed"
	case usbHigh:
		s += " high-speed"
	}
	if d.vendor != 0 {
		s += " id=0x" + hextoa(uint64(d.vendor)<<16|uint64(d.product))
	}
	return s
}

func (d *usbDevice) writeEP0Context() {
	ep := d.inputCtx + 2*d.c.ctxSize
	mmioWrite32(ep+4, 3<<1|4<<3|d.ep0Size<<16) // 3 retries, control endpoint
	mmioWrite64(ep+8, d.ep0.dequeuePointer())
	mmioWrite32(ep+16, 8)
}

// ---- transfers ----

func (d *usbDevice) getDescriptor(kind uint8, length uint16) uint8 {
	return d.control(0x80, usbGetDescriptor, uint16(kind)<<8, 0, length)
}

// control runs one control transfer with up to a page of data in
// d.buffer and returns the completion code.
func (d *usbDevice) control(requestType, request uint8, value, index, length uint16) uint8 {
	setup := uint64(requestType) | uint64(request)<<8 | uint64(value)<<16 |
		uint64(index)<<32 | uint64(length)<<48
	in := requestType&0x80 != 0
	kind := uint32(0) // transfer type in the setup TRB
	if length > 0 {
		kind = 2
		if in {
			kind = 3
			for i := uintptr(0); i < uintptr(length); i++ {
				mmioWrite8(d.buffer+i, 0)
			}
		}
	}
	d.ep0.push(setup, 8, trbSetup<<10|1<<6|kind<<16)
	if length > 0 {
		dir := uint32(0)
		if in {
			dir = 1 << 16
		}
		d.ep0.push(uint64(d.buffer), uint32(length), trbData<<10|dir)
	}
	dir := uint32(1 << 16)
	if length > 0 && in {
		dir = 0
	}
	d.ep0Code = ccTimeout
	d.ep0TRB = d.ep0.push(0, 0, trbStatus<<10|1<<5|dir)
	d.c.ring(d.slot, 1)

	deadline := tscDeadline(1000000)
	for d.ep0TRB != 0 && rdtsc() < deadline {
		d.c.poll()
		usbPause()
	}
	d.ep0TRB = 0
	code := d.ep0Code
	if code != ccSuccess && code != ccTimeout {
		d.recoverEndpoint(1, &d.ep0)
	}
	d.ep0Code = code
	return code
}

// transferEvent receives the transfer events of this device.
func (d *usbDevice) transferEvent(endpoint uint8, trb uintptr, code uint8, residue uint32) {
	if endpoint == 1 {
		// A data stage that ends early reports itself too; only the
		// status stage or an error finishes the transfer.
		if trb == d.ep0TRB || code != ccSuccess && code != ccShortPkt {
			d.ep0Code = code
			d.ep0TRB = 0
		}
		return
	}
	if endpoint == d.kbd.endpoint && endpoint != 0 {
		d.keyboardEvent(trb, code, residue)
	}
}

// recoverEndpoint restarts a halted endpoint behind everything that was
// queued on its ring.
func (d *usbDevice) recoverEndpoint(endpoint uint8, ring *xhciRing) {
	id := uint32(d.slot)<<24 | uint32(endpoint)<<16
	d.c.command(0, trbResetEP<<10|id)
	d.c.command(ring.dequeuePointer(), trbSetDequeue<<10|id)
}

// ---- hubs ----

func (d *usbDevice) startHub(config uint8) bool {
	if d.depth >= usbMaxDepth {
		return false
	}
	if d.control(0, usbSetConfig, uint16(config), 0, 0) != ccSuccess {
		return false
	}
	if d.control(0xA0, usbGetDescriptor, usbDescHub<<8, 0, 8) != ccSuccess {
		return false
	}
	ports := int(memRead8(d.buffer + 2))
	traits := uint32(memRead8(d.buffer + 3))
	powerMs := uint64(memRead8(d.buffer+5)) * 2
	if ports > usbMaxHubPorts {
		ports = usbMaxHubPorts
	}

	// Tell the controller that the device is a hub (4.6.6).
	c := d.c
	slotCtx := d.inputCtx + c.ctxSize
	for i := uintptr(0); i < 16; i += 4 {
		mmioWrite32(slotCtx+i, mmioRead32(d.deviceCtx+i))
	}
	mmioWrite32(slotCtx, mmioRead32(slotCtx)|1<<26)
	mmioWrite32(slotCtx+4, mmioRead32(slotCtx+4)&0x00FFFFFF|uint32(ports)<<24)
	if d.speed == usbHigh {
		mmioWrite32(slotCtx+8, mmioRead32(slotCtx+8)|traits>>5&3<<16)
	}
	mmioWrite32(slotCtx+12, 0)
	mmioWrite32(d.inputCtx, 0)
	mmioWrite32(d.inputCtx+4, 1)
	if code, _ := c.command(uint64(d.inputCtx), trbConfigureEP<<10|uint32(d.slot)<<24); code != ccSuccess {
		d.ep0Code = code
		return false
	}

	for port := 1; port <= ports; port++ {
		d.control(0x23, usbSetFeature, hubPortPower, uint16(port), 0)
	}
	usbDelay(powerMs + 100)
	d.hubPorts = ports
	return true
}
