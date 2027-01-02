// src/usb_kbd.go -- USB keyboards in the HID boot protocol.
//
// Turns the eight-byte boot reports into PS/2 set 1 scancodes and feeds
// them to processKeyboardScancode, so that everything above works as with
// a PS/2 keyboard.
//
// Design: impldoc/real_machine/03_usb_keyboard.md section 6.

package main

const (
	kbdBuffers    = 4 // queued reports
	kbdBufferSize = 64

	kbdRepeatDelay = 50 // ticks until the first repeat
	kbdRepeatRate  = 3  // ticks between repeats
)

type usbKeyboard struct {
	config     uint8
	iface      uint8
	address    uint8 // endpoint address
	interval   uint8
	packetSize uint32

	endpoint uint8 // device context index, 0 if this is no keyboard
	ring     xhciRing
	halted   bool
	errors   int

	last     [8]byte // previous report
	repeat   byte    // usage of the key that repeats, 0 for none
	repeatAt uint64  // tick
}

// findKeyboard looks through the configuration descriptor in d.buffer for
// a boot keyboard interface and its interrupt IN endpoint.
func (d *usbDevice) findKeyboard(total uintptr) bool {
	k := &d.kbd
	k.config = memRead8(d.buffer + 5)
	inside := false
	for off := uintptr(0); off+2 <= total; {
		p := d.buffer + off
		length := uintptr(memRead8(p))
		if length < 2 || off+length > total {
			return false
		}
		switch memRead8(p + 1) {
		case usbDescInterface:
			// HID class, boot subclass, keyboard protocol.
			inside = length >= 9 && memRead8(p+5) == 3 &&
				memRead8(p+6) == 1 && memRead8(p+7) == 1
			if inside {
				k.iface = memRead8(p + 2)
			}
		case usbDescEndpoint:
			if inside && length >= 7 && memRead8(p+2)&0x80 != 0 && memRead8(p+3)&3 == 3 {
				k.address = memRead8(p + 2)
				k.packetSize = uint32(memRead16(p+4)) & 0x7FF
				k.interval = memRead8(p + 6)
				return k.packetSize >= 1
			}
		}
		off += length
	}
	return false
}

// startKeyboard configures the device and queues the first reports.
func (d *usbDevice) startKeyboard() bool {
	c, k := d.c, &d.kbd
	index := k.address&0xF*2 + 1
	k.ring.init()

	// Slot context as the controller has it, now with more entries.
	slotCtx := d.inputCtx + c.ctxSize
	for i := uintptr(0); i < 16; i += 4 {
		mmioWrite32(slotCtx+i, mmioRead32(d.deviceCtx+i))
	}
	mmioWrite32(slotCtx, mmioRead32(slotCtx)&0x07FFFFFF|uint32(index)<<27)
	mmioWrite32(slotCtx+12, 0)
	mmioWrite32(d.inputCtx, 0)
	mmioWrite32(d.inputCtx+4, 1|1<<index)
	ep := slotCtx + uintptr(index)*c.ctxSize
	mmioWrite32(ep, d.intervalExponent(k.interval)<<16)
	mmioWrite32(ep+4, 3<<1|7<<3|k.packetSize<<16) // 3 retries, interrupt IN
	mmioWrite64(ep+8, k.ring.dequeuePointer())
	mmioWrite32(ep+16, k.packetSize|k.packetSize<<16)
	code, _ := c.command(uint64(d.inputCtx), trbConfigureEP<<10|uint32(d.slot)<<24)
	if code != ccSuccess {
		d.ep0Code = code
		return false
	}
	if d.control(0, usbSetConfig, uint16(k.config), 0, 0) != ccSuccess {
		return false
	}
	// Boot protocol, and reports only on changes. Keyboards may refuse
	// either and still work.
	d.control(0x21, 0x0B, 0, uint16(k.iface), 0)
	d.control(0x21, 0x0A, 0, uint16(k.iface), 0)

	k.endpoint = index
	usbKeyboards++
	for i := uintptr(0); i < kbdBuffers; i++ {
		// The reports share the page of the control buffer's upper half.
		d.queueReport(d.reportBuffer(i))
	}
	c.ring(d.slot, index)
	return true
}

// reportBuffer returns the address of report buffer i. Control transfers
// to a keyboard after startKeyboard have no data stage.
func (d *usbDevice) reportBuffer(i uintptr) uintptr {
	return d.buffer + pageSize/2 + i*kbdBufferSize
}

func (d *usbDevice) queueReport(buffer uintptr) {
	length := d.kbd.packetSize
	if length > kbdBufferSize {
		length = kbdBufferSize
	}
	// Interrupt on completion and on short packet.
	d.kbd.ring.push(uint64(buffer), length, trbNormal<<10|1<<5|1<<2)
}

// intervalExponent converts bInterval to the exponent in units of 125 us
// (6.2.3.6).
func (d *usbDevice) intervalExponent(interval uint8) uint32 {
	if interval == 0 {
		interval = 1
	}
	if d.speed == usbHigh {
		if interval > 16 {
			interval = 16
		}
		return uint32(interval) - 1
	}
	n := uint32(3) // 1 ms
	for v := interval; v > 1 && n < 10; v >>= 1 {
		n++
	}
	return n
}

// keyboardEvent handles the completion of one queued report.
func (d *usbDevice) keyboardEvent(trb uintptr, code uint8, residue uint32) {
	k := &d.kbd
	if code != ccSuccess && code != ccShortPkt {
		k.halted = true
		return
	}
	if trb < k.ring.base || trb >= k.ring.base+pageSize {
		return
	}
	k.errors = 0
	buffer := uintptr(memRead64(trb))
	length := mmioRead32(trb+8)&0x1FFFF - residue
	if length >= 3 {
		var report [8]byte
		for i := uint32(0); i < 8 && i < length; i++ {
			report[i] = mmioRead8(buffer + uintptr(i))
		}
		k.report(&report)
	}
	d.queueReport(buffer)
	d.c.ring(d.slot, k.endpoint)
}

// keyboardTick runs every tick: key repeat, and recovery after errors.
func (d *usbDevice) keyboardTick() {
	k := &d.kbd
	if k.repeat != 0 && pitTicks >= k.repeatAt {
		k.repeatAt = pitTicks + kbdRepeatRate
		usbSendKey(k.repeat, false)
	}
	if !k.halted {
		return
	}
	k.halted = false
	k.errors++
	if k.errors > 10 {
		serialPrintln("USB: " + d.name() + " too many errors, dropped")
		if d.parent != nil {
			d.parent.hubFailed[d.port] = true
		} else {
			d.c.portFailed[d.port] = true
		}
		d.remove()
		return
	}
	k.release()
	d.recoverEndpoint(k.endpoint, &k.ring)
	d.control(0x02, usbClearFeature, 0, uint16(k.address), 0)
	for i := uintptr(0); i < kbdBuffers; i++ {
		d.queueReport(d.reportBuffer(i))
	}
	d.c.ring(d.slot, k.endpoint)
}

func (d *usbDevice) keyboardGone() {
	d.kbd.release()
	d.kbd.endpoint = 0
	usbKeyboards--
	serialPrintln("USB: " + d.name() + " keyboard unplugged")
}

// release lets go of all keys.
func (k *usbKeyboard) release() {
	var none [8]byte
	k.report(&none)
}

// report compares a boot report with the previous one: byte 0 has the
// modifier bits, bytes 2-7 the keys that are down.
func (k *usbKeyboard) report(now *[8]byte) {
	if now[2] == 1 {
		return // too many keys
	}
	for bit := 0; bit < 8; bit++ {
		was, is := k.last[0]>>uint(bit)&1, now[0]>>uint(bit)&1
		if was != is {
			usbSendKey(0xE0+byte(bit), is == 0)
		}
	}
	for i := 2; i < 8; i++ {
		if key := k.last[i]; key > 3 && !reportHas(now, key) {
			usbSendKey(key, true)
			if k.repeat == key {
				k.repeat = 0
			}
		}
	}
	for i := 2; i < 8; i++ {
		if key := now[i]; key > 3 && !reportHas(&k.last, key) {
			usbSendKey(key, false)
			k.repeat = key
			k.repeatAt = pitTicks + kbdRepeatDelay
		}
	}
	k.last = *now
}

func reportHas(report *[8]byte, key byte) bool {
	for i := 2; i < 8; i++ {
		if report[i] == key {
			return true
		}
	}
	return false
}

// usbSendKey passes one key change on as a set 1 scancode.
func usbSendKey(usage byte, released bool) {
	code := usageToScancode(usage)
	if code == 0 {
		return
	}
	make := uint8(code)
	if released {
		make |= 0x80
	}
	// The PS/2 interrupt handler shares the modifier state.
	flags := readFlags()
	cli()
	if code&0x100 != 0 {
		processKeyboardScancode(0xE0)
	}
	processKeyboardScancode(make)
	restoreFlags(flags)
}

// hidScancodes maps HID usages 0x04-0x38 to set 1 make codes.
var hidScancodes = [...]uint8{
	0x1E, 0x30, 0x2E, 0x20, 0x12, 0x21, 0x22, 0x23, 0x17, 0x24, // a-j
	0x25, 0x26, 0x32, 0x31, 0x18, 0x19, 0x10, 0x13, 0x1F, 0x14, // k-t
	0x16, 0x2F, 0x11, 0x2D, 0x15, 0x2C, // u-z
	0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, // 1-0
	0x1C, 0x01, 0x0E, 0x0F, 0x39, // enter, escape, backspace, tab, space
	0x0C, 0x0D, 0x1A, 0x1B, 0x2B, 0x2B, // - = [ ] \ and its non-US twin
	0x27, 0x28, 0x29, 0x33, 0x34, 0x35, // ; ' ` , . /
}

// usageToScancode returns the make code for a HID usage, with bit 8 set
// if it has the E0 prefix, or 0 for keys gooos has no use for.
//
// Keypad digits are sent as the digit row, since the keyboard driver has
// no Num Lock. Right Ctrl and right Alt are sent as the left ones,
// because processKeyboardScancode would carry the prefix over to the
// next key.
func usageToScancode(usage byte) uint16 {
	if i := int(usage) - 4; i >= 0 && i < len(hidScancodes) {
		return uint16(hidScancodes[i])
	}
	if usage >= 0x3A && usage <= 0x43 { // F1-F10
		return uint16(usage) - 0x3A + 0x3B
	}
	if usage >= 0x59 && usage <= 0x62 { // keypad 1-9, 0
		return uint16(usage) - 0x59 + 0x02
	}
	switch usage {
	case 0x44, 0x45: // F11, F12
		return uint16(usage) - 0x44 + 0x57
	case 0x49: // insert
		return 0x152
	case 0x4A: // home
		return 0x147
	case 0x4B: // page up
		return 0x149
	case 0x4C: // delete
		return 0x153
	case 0x4D: // end
		return 0x14F
	case 0x4E: // page down
		return 0x151
	case 0x4F: // right
		return 0x14D
	case 0x50: // left
		return 0x14B
	case 0x51: // down
		return 0x150
	case 0x52: // up
		return 0x148
	case 0x54: // keypad /
		return 0x35
	case 0x56: // keypad -
		return 0x0C
	case 0x58: // keypad enter
		return 0x1C
	case 0x63: // keypad .
		return 0x34
	case 0x64, 0x87, 0x89: // extra keys of ISO and Japanese keyboards
		return 0x2B
	case 0xE0, 0xE4: // control
		return scLCtrl
	case 0xE1:
		return scLShift
	case 0xE5:
		return scRShift
	case 0xE2, 0xE6: // alt
		return scLAlt
	}
	return 0
}
