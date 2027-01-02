// src/rtl8125.go -- Realtek RTL8125 2.5 Gb/s Ethernet, polled.
//
// Port of OpenBSD's sys/dev/pci/if_rge.c, revision 1.53, with its
// notice:
//
// Copyright (c) 2019, 2020, 2023-2026
//	Kevin Lo <kevlo@openbsd.org>
//
// Permission to use, copy, modify, and distribute this software for any
// purpose with or without fee is hereby granted, provided that the above
// copyright notice and this permission notice appear in all copies.
//
// THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
// WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
// MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
// ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
// WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
// ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
// OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
//
// Reduced to one receive queue and one transmit queue, without offloads,
// interrupts and microcode. The functions name the OpenBSD function they
// follow. Realtek publishes no manual; where a register has no name
// here, it has none there either.
//
// Design: impldoc/real_machine/04_rtl8125_ethernet.md.

package main

const (
	rtlVendorID = 0x10EC
	rtlDeviceID = 0x8125
)

// Registers.
const (
	rtlMAC0        = 0x0000
	rtlMAR0        = 0x0008
	rtlTxDescLo    = 0x0020
	rtlTxDescHi    = 0x0024
	rtlIntCfg0     = 0x0034
	rtlCmd         = 0x0037 // 0x04 transmit on, 0x08 receive on, 0x10 reset, 0x80 stop request
	rtlIMR         = 0x0038
	rtlISR         = 0x003C
	rtlTxCfg       = 0x0040
	rtlRxCfg       = 0x0044
	rtlEECmd       = 0x0050 // 0xC0 unlocks the configuration registers
	rtlCfg1        = 0x0052
	rtlCfg2        = 0x0053
	rtlCfg3        = 0x0054
	rtlCfg5        = 0x0056
	rtlTDFNR       = 0x0057
	rtlTimerInt0   = 0x0058
	rtlTimerInt1   = 0x005C
	rtlCSIData     = 0x0064
	rtlCSIAddr     = 0x0068
	rtlPhyStatus   = 0x006C
	rtlPMCH        = 0x006F
	rtlIntCfg1     = 0x007A
	rtlEPHY        = 0x0080
	rtlTimerInt2   = 0x008C
	rtlTxStart     = 0x0090
	rtlMacOCP      = 0x00B0
	rtlPhyOCP      = 0x00B8
	rtlDLLPR       = 0x00D0
	rtlTwiCmd      = 0x00D2
	rtlMcuCmd      = 0x00D3
	rtlRxDescType  = 0x00D8
	rtlRxMaxSize   = 0x00DA
	rtlCPlusCmd    = 0x00E0
	rtlIM          = 0x00E2
	rtlRxDescLo    = 0x00E4
	rtlRxDescHi    = 0x00E8
	rtlPPSW        = 0x00F2
	rtlTimerInt3   = 0x00F4
	rtlIntMiti     = 0x0A00
	rtlAddr0       = 0x19E0
	rtlAddr1       = 0x19E4
	rtlRSSCtrl     = 0x4500
	rtlRxQueueCtrl = 0x4800
	rtlTxIdleTimer = 0x6048

	rtlRxFilter  = 0x3F // accept bits of rtlRxCfg
	rtlUnlockCfg = 0xC0
	rtlBusy      = 0x80000000
)

// Descriptor bits. Receive descriptors come in two layouts.
const (
	rtlOwn     = 0x80000000
	rtlEndRing = 0x40000000
	rtlTxFrame = 0x30000000 // first and last segment
	rtlLenMask = 0x3FFF

	rtlRxFirstLastV1 = 0x03000000
	rtlRxErrorV1     = 0x00100000
	rtlRxFirstLastV2 = 0x30000000
	rtlRxErrorV2     = 0x00400000

	rtlTxCount   = 64
	rtlTxSize    = 32
	rtlRxCount   = 256
	rtlBufSize   = 2048
	rtlTxStuckMs = 5000
)

// Chip generations the driver knows.
const (
	rtl8125A = iota + 1
	rtl8125B
	rtl8125BP
	rtl8125D
)

type rtl8125 struct {
	pci  *PCIDevice
	regs uintptr
	kind int
	xid  uint32
	rxV2 bool

	txRing, rxRing uintptr
	txBufs, rxBufs uintptr
	rxDescSize     uintptr
	txNext, rxNext uintptr
	txOldest       uintptr // first descriptor not yet seen as done

	stopped     bool // transmit refuses frames during a restart
	txStuckAt   uint64
	txStuckSlot uintptr
	rxErrors    uint64
	restarts    uint64
}

var (
	rtl       rtl8125
	rtlDriver nicDriver
	rtlReason string // why a chip that is there is not in use
)

// rtl8125Init looks for the chip and, if it works, makes it the network
// interface. Follows rge_attach.
func rtl8125Init() {
	for i := 0; i < pciDeviceCount; i++ {
		d := &pciDevices[i]
		if d.VendorID != rtlVendorID || d.DeviceID != rtlDeviceID {
			continue
		}
		rtl.pci = d
		if rtlReason = rtl.attach(); rtlReason != "" {
			serialPrintln("RTL8125: " + rtlReason)
			return
		}
		rtlDriver.transmit = rtl8125Transmit
		rtlDriver.receive = rtl8125Receive
		rtlDriver.linkMbps = rtl8125Link
		rtlDriver.watch = rtl8125Watch
		activeNIC = &rtlDriver
		return
	}
}

func (r *rtl8125) attach() string {
	r.pci.enable()
	addr, size := r.pci.memBAR(2)
	if addr == 0 {
		return "no register BAR"
	}
	if size > 1<<16 {
		size = 1 << 16
	}
	r.regs = mmioMap(addr, uintptr(size), mmioUncached)
	if r.regs == 0 {
		return "cannot map registers"
	}

	config := r.read32(rtlTxCfg)
	if config == 0xFFFFFFFF {
		return "registers do not answer"
	}
	r.xid = config >> 20 & 0x7CF
	name := ""
	switch r.xid {
	case 0x609:
		r.kind, name = rtl8125A, "RTL8125A"
	case 0x641:
		r.kind, name = rtl8125B, "RTL8125B"
	case 0x681:
		r.kind, name = rtl8125BP, "RTL8125BP"
	case 0x688, 0x689:
		r.kind, name = rtl8125D, "RTL8125D"
	default:
		return "unknown chip, XID=0x" + hextoa(uint64(r.xid))
	}
	r.rxV2 = r.kind == rtl8125BP || r.kind == rtl8125D
	r.rxDescSize = 32
	if r.rxV2 {
		r.rxDescSize = 16
	}

	lo, hi := r.read32(rtlAddr0), r.read16(rtlAddr1)
	rtlDriver.name = name
	rtlDriver.mac = [6]byte{byte(lo), byte(lo >> 8), byte(lo >> 16), byte(lo >> 24),
		byte(hi), byte(hi >> 8)}
	serialPrintln(name + ": XID=0x" + hextoa(uint64(r.xid)) +
		" rev=0x" + hextoa(uint64(r.pci.Revision)) +
		" MAC=" + macToString(rtlDriver.mac))

	// Rings need 256-byte alignment; whole pages have it.
	r.txRing = allocPagesContig(1)
	r.rxRing = allocPagesContig(int((rtlRxCount*r.rxDescSize + pageSize - 1) / pageSize))
	r.txBufs = allocPagesContig(rtlTxCount * rtlBufSize / pageSize)
	r.rxBufs = allocPagesContig(rtlRxCount * rtlBufSize / pageSize)

	return r.start()
}

// ---- register access ----

func (r *rtl8125) read8(reg uintptr) uint8       { return mmioRead8(r.regs + reg) }
func (r *rtl8125) read16(reg uintptr) uint16     { return mmioRead16(r.regs + reg) }
func (r *rtl8125) read32(reg uintptr) uint32     { return mmioRead32(r.regs + reg) }
func (r *rtl8125) write8(reg uintptr, v uint8)   { mmioWrite8(r.regs+reg, v) }
func (r *rtl8125) write16(reg uintptr, v uint16) { mmioWrite16(r.regs+reg, v) }
func (r *rtl8125) write32(reg uintptr, v uint32) { mmioWrite32(r.regs+reg, v) }

// update8 clears and then sets bits of a register.
func (r *rtl8125) update8(reg uintptr, clear, set uint8) {
	r.write8(reg, r.read8(reg)&^clear|set)
}

func (r *rtl8125) macWrite(reg, v uint16) {
	r.write32(rtlMacOCP, rtlBusy|uint32(reg>>1)<<16|uint32(v))
}

func (r *rtl8125) macRead(reg uint16) uint16 {
	r.write32(rtlMacOCP, uint32(reg>>1)<<16)
	return uint16(r.read32(rtlMacOCP))
}

func (r *rtl8125) macUpdate(reg, clear, set uint16) {
	r.macWrite(reg, r.macRead(reg)&^clear|set)
}

// waitBusy waits for the busy bit of an indirect access register to
// reach the wanted state. Writes end with the bit clear, reads with it
// set.
func (r *rtl8125) waitBusy(reg uintptr, set bool) uint32 {
	v := uint32(0)
	for i := 0; i < 20000; i++ {
		udelay(1)
		v = r.read32(reg)
		if v&rtlBusy != 0 == set {
			break
		}
	}
	return v
}

func (r *rtl8125) phyWrite(reg, v uint16) {
	r.write32(rtlPhyOCP, rtlBusy|uint32(reg>>1)<<16|uint32(v))
	r.waitBusy(rtlPhyOCP, false)
}

func (r *rtl8125) phyRead(reg uint16) uint16 {
	r.write32(rtlPhyOCP, uint32(reg>>1)<<16)
	return uint16(r.waitBusy(rtlPhyOCP, true))
}

func (r *rtl8125) phyUpdate(reg, clear, set uint16) {
	r.phyWrite(reg, r.phyRead(reg)&^clear|set)
}

// phySRAM updates a PHY parameter behind an address and a data register.
func (r *rtl8125) phySRAM(addrReg, addr, clear, set uint16) {
	r.phyWrite(addrReg, addr)
	r.phyUpdate(addrReg+2, clear, set)
}

// miiReg maps a standard MII register into the PHY's address space.
func miiReg(reg uint16) uint16 { return (0xA40+reg/8)<<4 + reg%8*2 }

func (r *rtl8125) ephyWrite(reg, v uint16) {
	r.write32(rtlEPHY, rtlBusy|uint32(reg&0x7F)<<16|uint32(v))
	r.waitBusy(rtlEPHY, false)
	udelay(20)
}

func (r *rtl8125) csiRead(reg uint32) uint32 {
	r.write32(rtlCSIAddr, reg&0xFFF|0xF<<12)
	r.waitBusy(rtlCSIAddr, true)
	udelay(20)
	return r.read32(rtlCSIData)
}

func (r *rtl8125) csiWrite(reg, v uint32) {
	r.write32(rtlCSIData, v)
	r.write32(rtlCSIAddr, reg&0xFFF|0xF<<12|rtlBusy)
	r.waitBusy(rtlCSIAddr, false)
	udelay(20)
}

// ---- bring-up ----

// start resets the chip and brings it to the point where the PHY
// negotiates a link. Follows rge_init.
func (r *rtl8125) start() string {
	r.disableInterrupts()
	if !r.reset() {
		return "reset does not finish"
	}
	r.macUpdate(0xC0AC, 0x1F80, 0)

	r.setMAC(rtlDriver.mac)
	r.initRings()

	// rge_chipinit
	if !r.exitOOB() {
		return "reset does not finish"
	}
	r.phyPowerUp()
	r.hwInit()
	r.disableInterrupts()
	if !r.reset() {
		return "reset does not finish"
	}
	if !r.phyConfig() {
		return "PHY reset does not finish"
	}
	r.macConfig()
	r.advertise()

	r.write8(rtlCmd, 0x0C) // transmit and receive on
	return ""
}

// disableInterrupts follows the first half of rge_hw_reset.
func (r *rtl8125) disableInterrupts() {
	r.write32(rtlIMR, 0)
	r.write32(rtlISR, r.read32(rtlISR))
	r.write32(rtlTimerInt0, 0)
	r.write32(rtlTimerInt1, 0)
	r.write32(rtlTimerInt2, 0)
	r.write32(rtlTimerInt3, 0)
}

// reset follows rge_reset.
func (r *rtl8125) reset() bool {
	r.write32(rtlRxCfg, r.read32(rtlRxCfg)&^rtlRxFilter)
	r.update8(rtlPPSW, 0, 0x08) // gate received data
	r.update8(rtlCmd, 0, 0x80)
	udelay(200)
	for i := 0; i < 3000; i++ { // both FIFOs empty
		udelay(50)
		if r.read8(rtlMcuCmd)&0x30 == 0x30 {
			break
		}
	}
	if r.kind != rtl8125A {
		for i := 0; i < 3000; i++ {
			udelay(50)
			if r.read16(rtlIM)&0x0103 == 0x0103 {
				break
			}
		}
	}
	r.write8(rtlCmd, r.read8(rtlCmd)&0x0C)
	r.write8(rtlCmd, 0x10)
	for i := 0; i < 100; i++ {
		udelay(100)
		if r.read8(rtlCmd)&0x10 == 0 {
			return true
		}
	}
	return false
}

// exitOOB takes the chip out of the mode in which it serves wake-on-LAN
// and management. Follows rge_exit_oob.
func (r *rtl8125) exitOOB() bool {
	r.macWrite(0xC0BC, 0x00FF)
	if !r.reset() {
		return false
	}
	r.update8(rtlMcuCmd, 0x80, 0)
	r.macUpdate(0xE8DE, 0x4000, 0)
	r.waitFIFO()
	r.macWrite(0xC0AA, 0x06BE)
	r.macWrite(0xC0A6, (14125+1500)>>4)
	r.macWrite(0xC01E, 0x5555)
	r.waitFIFO()

	if r.macRead(0xD42C)&0x0100 != 0 {
		r.waitPHYState(2)
		r.macUpdate(0xD42C, 0x0100, 0)
		if r.kind != rtl8125A {
			r.phyUpdate(0xA466, 0x0001, 0)
		}
		r.phyUpdate(0xA468, 0x000A, 0)
	}
	return true
}

func (r *rtl8125) waitFIFO() {
	for i := 0; i < 10; i++ {
		udelay(100)
		if r.read16(rtlTwiCmd)&0x0200 != 0 {
			return
		}
	}
}

func (r *rtl8125) waitPHYState(want uint16) {
	for i := 0; i < 100; i++ {
		if r.phyRead(0xA420)&7 == want {
			return
		}
		udelay(1000)
	}
}

// phyPowerUp follows rge_set_phy_power.
func (r *rtl8125) phyPowerUp() {
	r.update8(rtlPMCH, 0, 0xC0)
	r.phyWrite(miiReg(0), 0x1000)
	r.waitPHYState(3)
}

// hwInit follows rge_hw_init. The MAC patch break points are cleared and
// no patch is loaded.
func (r *rtl8125) hwInit() {
	r.disableLinkPowerSaving()
	r.update8(0xF1, 0x80, 0)
	if r.kind == rtl8125D {
		r.macUpdate(0xD434, 0, 0x0002)
	}
	r.macUpdate(0xD40A, 0x0010, 0)
	r.macWrite(0xFC48, 0)
	for reg := uint16(0xFC28); reg < 0xFC48; reg += 2 {
		r.macWrite(reg, 0)
	}
	udelay(3000)
	r.macWrite(0xFC26, 0)
	if r.kind == rtl8125A && r.phyRead(0xC416) != 0x0500 {
		r.phyPatchRequest(true)
		r.phyWrite(0xC416, 0)
		r.phyWrite(0xC416, 0x0500)
		r.phyPatchRequest(false)
	}
}

// disableLinkPowerSaving follows rge_disable_aspm_clkreq.
func (r *rtl8125) disableLinkPowerSaving() {
	locked := r.read8(rtlEECmd)&rtlUnlockCfg != rtlUnlockCfg
	if locked {
		r.update8(rtlEECmd, 0, rtlUnlockCfg)
	}
	r.update8(rtlCfg2, 0x80, 0)
	r.update8(rtlCfg5, 0x01, 0)
	if locked {
		r.update8(rtlEECmd, rtlUnlockCfg, 0)
	}
}

// phyPatchRequest follows rge_patch_phy_mcu.
func (r *rtl8125) phyPatchRequest(on bool) {
	if on {
		r.phyUpdate(0xB820, 0, 0x0010)
	} else {
		r.phyUpdate(0xB820, 0x0010, 0)
	}
	for i := 0; i < 1000; i++ {
		if r.phyRead(0xB800)&0x0040 != 0 == on {
			return
		}
		udelay(100)
	}
}

// phyConfig resets the PHY, applies the table of the chip, and turns the
// power saving modes off. Follows rge_phy_config.
func (r *rtl8125) phyConfig() bool {
	if r.kind == rtl8125B { // rge_ephy_config_mac_r25b
		r.ephyWrite(0x0B, 0xA908)
		r.ephyWrite(0x1E, 0x20EB)
		r.ephyWrite(0x22, 0x0023)
		r.ephyWrite(0x02, 0x60C2)
		r.ephyWrite(0x29, 0xFF00)
		r.ephyWrite(0x4B, 0xA908)
		r.ephyWrite(0x5E, 0x28EB)
		r.ephyWrite(0x62, 0x0023)
		r.ephyWrite(0x42, 0x60C2)
		r.ephyWrite(0x69, 0xFF00)
	}

	r.phyUpdate(miiReg(4), 0x01E0, 0)
	r.phyUpdate(miiReg(9), 0x0300, 0)
	r.phyUpdate(0xA5D4, 0x0080, 0)
	r.phyWrite(miiReg(0), 0x9200) // reset, negotiate
	done := false
	for i := 0; i < 2500 && !done; i++ {
		done = r.phyRead(miiReg(0))&0x8000 == 0
		udelay(1000)
	}
	if !done {
		return false
	}

	r.phyWrite(0xA436, 0x801E)
	serialPrintln(rtlDriver.name + ": PHY patch version 0x" +
		hextoa(uint64(r.phyRead(0xA438))) + " (none loaded by gooos)")

	switch r.kind {
	case rtl8125B: // rge_phy_config_mac_r25b
		r.phyUpdate(0xA442, 0, 0x0800)
		r.phyUpdate(0xAC46, 0x00F0, 0x0090)
		r.phyUpdate(0xAD30, 0x0003, 0x0001)
		r.phySRAM(0xB87C, 0x80F5, 0xFFFF, 0x760E)
		r.phySRAM(0xB87C, 0x8107, 0xFFFF, 0x360E)
		r.phySRAM(0xB87C, 0x8551, 0xFF00, 0x0800)
		r.phyUpdate(0xBF00, 0xE000, 0xA000)
		r.phyUpdate(0xBF46, 0x0F00, 0x0300)
		for i := uint16(0); i < 10; i++ {
			r.phySRAM(0xA436, 0x8044+i*6, 0xFFFF, 0x2417)
		}
		r.phyUpdate(0xA4CA, 0, 0x0040)
		r.phyUpdate(0xBF84, 0xE000, 0xA000)
		r.phySRAM(0xA436, 0x8170, 0x2700, 0xD800)
		r.phySRAM(0xB87C, 0x8015, 0, 0x0100)
		r.phyRead(0xB906)
		r.phyUpdate(0xA424, 0, 0x0008)
	case rtl8125BP: // rge_phy_config_mac_r25bp
		r.phyUpdate(0xA442, 0, 0x0800)
		r.phySRAM(0xA436, 0x8010, 0x0800, 0)
		r.phySRAM(0xB87C, 0x8088, 0xFF00, 0x9000)
		r.phySRAM(0xB87C, 0x808F, 0xFF00, 0x9000)
		r.phySRAM(0xA436, 0x8174, 0x2000, 0x1800)
	default:
		r.phyUpdate(0xA442, 0, 0x0800)
	}

	r.phyUpdate(0xA5B4, 0x8000, 0)

	// Energy efficient Ethernet off.
	r.macUpdate(0xE040, 0x0003, 0)
	if r.kind == rtl8125A {
		r.macUpdate(0xEB62, 0x0006, 0)
		r.phyUpdate(0xA432, 0x0010, 0)
	} else {
		r.phyUpdate(0xA432, 0, 0x0010)
	}
	r.phyUpdate(0xA5D0, 0x0006, 0)
	r.phyUpdate(0xA6D4, 0x0001, 0)
	r.phyUpdate(0xA6D8, 0x0010, 0)
	r.phyUpdate(0xA428, 0x0080, 0)
	r.phyUpdate(0xA4A2, 0x0200, 0)
	r.macUpdate(0xE052, 0x0001, 0)
	r.phyUpdate(0xA442, 0x3000, 0)
	r.phyUpdate(0xA430, 0x8000, 0)
	return true
}

// setMAC follows rge_set_macaddr.
func (r *rtl8125) setMAC(mac [6]byte) {
	r.update8(rtlEECmd, 0, rtlUnlockCfg)
	r.write32(rtlMAC0, uint32(mac[0])|uint32(mac[1])<<8|uint32(mac[2])<<16|uint32(mac[3])<<24)
	r.write32(rtlMAC0+4, uint32(mac[4])|uint32(mac[5])<<8)
	r.update8(rtlEECmd, rtlUnlockCfg, 0)
}

// macConfig programs rings, filters and everything around them. Follows
// the long middle part of rge_init.
func (r *rtl8125) macConfig() {
	r.update8(rtlEECmd, 0, rtlUnlockCfg)
	r.update8(0xF1, 0x80, 0)
	r.disableLinkPowerSaving()
	r.write16(rtlTxIdleTimer, 1500+14+32)

	r.write32(rtlRxDescLo, uint32(r.rxRing))
	r.write32(rtlRxDescHi, uint32(uint64(r.rxRing)>>32))
	r.write32(rtlTxDescLo, uint32(r.txRing))
	r.write32(rtlTxDescHi, uint32(uint64(r.txRing)>>32))

	switch r.kind {
	case rtl8125A:
		r.write32(rtlRxCfg, 0x41000400)
	case rtl8125B:
		r.write32(rtlRxCfg, 0x41000C00)
	default:
		r.write32(rtlRxCfg, 0x40200C00) // without the V1 descriptor bit
	}
	r.write32(rtlTxCfg, 0x03000700)

	r.csiWrite(0x70C, r.csiRead(0x70C)&^0x3F000000|0x27000000)
	if !r.rxV2 {
		r.write16(0x0382, 0x221B)
	}
	r.write32(rtlRSSCtrl, 0)
	r.write16(rtlRxQueueCtrl, r.read16(rtlRxQueueCtrl)&^0x001C)
	r.update8(rtlCfg1, 0x10, 0)

	r.macWrite(0xC140, 0xFFFF)
	r.macWrite(0xC142, 0xFFFF)
	r.macUpdate(0xEB58, 0, 0x0001) // 32-byte transmit descriptors
	if r.rxV2 {
		r.update8(rtlRxDescType, 0x01, 0x02) // keep the CRC; 16-byte descriptors
	}
	if r.kind == rtl8125B {
		r.macUpdate(0xE614, 0x0700, 0x0200)
	} else {
		r.macUpdate(0xE614, 0x0700, 0x0300)
	}
	r.macUpdate(0xE63E, 0x0C00, 0)
	r.macUpdate(0xE63E, 0x0030, 0x0020)
	r.macUpdate(0xC0B4, 0x0001, 0)
	r.macUpdate(0xC0B4, 0, 0x0001)
	r.macUpdate(0xC0B4, 0, 0x000C)
	r.macUpdate(0xEB6A, 0x00FF, 0x0033)
	r.macUpdate(0xEB50, 0x03E0, 0x0040)
	r.macUpdate(0xE056, 0x00F0, 0)
	r.write8(rtlTDFNR, 0x10)
	r.macUpdate(0xE040, 0x1000, 0)
	r.macUpdate(0xEA1C, 0x0003, 0x0001)
	if r.kind == rtl8125D {
		r.macWrite(0xE0C0, 0x4403)
	} else {
		r.macWrite(0xE0C0, 0x4400)
	}
	r.macUpdate(0xE052, 0x0088, 0x0060)
	r.macUpdate(0xD430, 0x0FFF, 0x045F)
	r.update8(rtlDLLPR, 0, 0xC0)
	r.update8(rtlPPSW, 0, 0x40)
	if r.kind == rtl8125A {
		r.update8(rtlMcuCmd, 0, 0x01)
	}
	r.macUpdate(0xE080, 0x0002, 0)
	r.macUpdate(0xEA1C, 0x0004, 0)
	r.macUpdate(0xEB54, 0, 0x0001)
	udelay(1)
	r.macUpdate(0xEB54, 0x0001, 0)
	r.write16(0x1880, r.read16(0x1880)&^0x0030)

	if r.kind != rtl8125A {
		clear := uint8(0x01)
		if r.rxV2 {
			clear |= 0x20
		}
		r.update8(rtlIntCfg0, clear, 0)
	}
	r.disableInterrupts()
	timers := uintptr(64)
	if r.kind == rtl8125B {
		timers = 32
	}
	for i := uintptr(0); i < timers; i++ {
		r.write32(rtlIntMiti+i*4, 0)
	}
	if r.kind == rtl8125B {
		r.update8(rtlIntCfg0, 0x06, 0)
		r.write16(rtlIntCfg1, 0)
	}

	r.macUpdate(0xC0AC, 0, 0x1F80)
	r.macWrite(0xE098, 0xC302)
	r.macUpdate(0xE032, 0x0003, 0)
	r.csiWrite(0x98, r.csiRead(0x98)&^0x0000FF00)
	udelay(20)
	r.macUpdate(0xE092, 0x00FF, 0)
	if r.kind == rtl8125D {
		r.macUpdate(0xD3F0, 0x0001, 0)
		r.macUpdate(0xD3F2, 0x0001, 0)
		r.macUpdate(0xE85A, 0x0040, 0)
	}
	r.write16(rtlCPlusCmd, r.read16(rtlCPlusCmd)|0x0020)
	r.read16(rtlCPlusCmd)
	if r.rxV2 {
		r.write16(rtlRxMaxSize, 16384|0x8000)
	} else {
		r.write16(rtlRxMaxSize, 16384)
	}

	r.update8(rtlPPSW, 0x08, 0) // let received data through

	// rge_iff: own address and broadcast, no multicast.
	r.write32(rtlRxCfg, r.read32(rtlRxCfg)&^rtlRxFilter|0x0A)
	r.write32(rtlMAR0, 0)
	r.write32(rtlMAR0+4, 0)

	r.disableLinkPowerSaving()
	r.update8(rtlEECmd, rtlUnlockCfg, 0)
	udelay(10)
}

// advertise starts negotiation with all speeds up to 2.5 Gb/s, or up to
// 1 Gb/s with the option net=1g. Follows rge_ifmedia_upd.
func (r *rtl8125) advertise() {
	r.phyUpdate(0xA428, 0x0200, 0)
	r.phyUpdate(0xA5EA, 0x0001, 0)
	multi := uint16(0x0080)
	if optNet1G {
		multi = 0
	}
	// 10 and 100 Mb/s both ways, pause; then 1 Gb/s. Bit 0 is the
	// IEEE 802.3 selector.
	r.phyWrite(miiReg(4), 0x01E0|0x0C00|1)
	r.phyWrite(miiReg(9), 0x0300)
	r.phyUpdate(0xA5D4, 0x0080, multi)
	r.phyWrite(miiReg(0), 0x9200)
}

// ---- rings ----

func (r *rtl8125) initRings() {
	for i := uintptr(0); i < rtlTxCount; i++ {
		desc := r.txRing + i*rtlTxSize
		for off := uintptr(0); off < rtlTxSize; off += 8 {
			mmioWrite64(desc+off, 0)
		}
	}
	mmioWrite32(r.txRing+(rtlTxCount-1)*rtlTxSize, rtlEndRing)
	r.txNext, r.txOldest = 0, 0
	for i := uintptr(0); i < rtlRxCount; i++ {
		r.armRx(i)
	}
	r.rxNext = 0
	memFence()
}

// rxStatusAddr returns the address of the status word of a receive
// descriptor.
func (r *rtl8125) rxStatusAddr(i uintptr) uintptr {
	if r.rxV2 {
		return r.rxRing + i*16 + 12
	}
	return r.rxRing + i*32 + 28
}

// armRx gives receive descriptor i to the chip, which overwrites the
// buffer address when it reports a frame.
func (r *rtl8125) armRx(i uintptr) {
	desc := r.rxRing + i*r.rxDescSize
	buffer := uint64(r.rxBufs + i*rtlBufSize)
	if r.rxV2 {
		mmioWrite64(desc, buffer)
		mmioWrite32(desc+8, 0)
	} else {
		mmioWrite64(desc+16, buffer)
		mmioWrite32(desc+24, 0)
	}
	status := uint32(rtlOwn | rtlBufSize)
	if i == rtlRxCount-1 {
		status |= rtlEndRing
	}
	memFence()
	mmioWrite32(r.rxStatusAddr(i), status)
}

// rtl8125Transmit queues one frame. Runs under nicLock.
func rtl8125Transmit(frame []byte) bool {
	r := &rtl
	n := uintptr(len(frame))
	if r.stopped || n < 14 || n > 1518 {
		return false
	}
	i := r.txNext
	desc := r.txRing + i*rtlTxSize
	if mmioRead32(desc)&rtlOwn != 0 {
		return false // ring full
	}
	buffer := r.txBufs + i*rtlBufSize
	for k := uintptr(0); k < n; k++ {
		mmioWrite8(buffer+k, frame[k])
	}
	for ; n < 60; n++ {
		mmioWrite8(buffer+n, 0)
	}
	status := rtlTxFrame | uint32(n)
	if i == rtlTxCount-1 {
		status |= rtlEndRing
	}
	mmioWrite32(desc+4, 0)
	mmioWrite64(desc+8, uint64(buffer))
	memFence()
	mmioWrite32(desc, status|rtlOwn)
	memFence()
	r.write16(rtlTxStart, 1)
	r.txNext = (i + 1) % rtlTxCount
	return true
}

// rtl8125Receive returns the next good frame, or nil.
func rtl8125Receive() []byte {
	r := &rtl
	for {
		i := r.rxNext
		status := mmioRead32(r.rxStatusAddr(i))
		if status&rtlOwn != 0 {
			return nil
		}
		memFence()
		whole, failed := uint32(rtlRxFirstLastV1), uint32(rtlRxErrorV1)
		if r.rxV2 {
			whole, failed = rtlRxFirstLastV2, rtlRxErrorV2
		}
		var frame []byte
		length := uintptr(status & rtlLenMask)
		if status&whole == whole && status&failed == 0 && length > 4 && length <= rtlBufSize {
			buffer := r.rxBufs + i*rtlBufSize
			frame = make([]byte, length-4) // without the CRC
			for k := range frame {
				frame[k] = mmioRead8(buffer + uintptr(k))
			}
		} else {
			r.rxErrors++
		}
		r.armRx(i)
		r.rxNext = (i + 1) % rtlRxCount
		if frame != nil {
			return frame
		}
	}
}

// rtl8125Link returns the speed of the link, 0 if there is none.
func rtl8125Link() uint32 {
	status := rtl.read16(rtlPhyStatus)
	switch {
	case status&0x0002 == 0 || status == 0xFFFF:
		return 0
	case status&0x0400 != 0:
		return 2500
	case status&0x0010 != 0:
		return 1000
	case status&0x0008 != 0:
		return 100
	}
	return 10
}

// rtl8125Watch restarts the chip if a frame stays in the transmit ring
// for seconds although the link is up.
func rtl8125Watch() {
	r := &rtl
	flags := nicLock.Acquire()
	for r.txOldest != r.txNext && mmioRead32(r.txRing+r.txOldest*rtlTxSize)&rtlOwn == 0 {
		r.txOldest = (r.txOldest + 1) % rtlTxCount
	}
	waiting, slot := r.txOldest != r.txNext, r.txOldest
	nicLock.Release(flags)

	if !waiting || rtl8125Link() == 0 || slot != r.txStuckSlot {
		r.txStuckSlot = slot
		r.txStuckAt = pitTicks + rtlTxStuckMs/10
		return
	}
	if pitTicks < r.txStuckAt {
		return
	}
	r.restarts++
	serialPrintln(rtlDriver.name + ": transmit stuck, restarting the chip")
	flags = nicLock.Acquire()
	r.stopped = true
	nicLock.Release(flags)
	reason := r.start()
	if reason != "" {
		serialPrintln(rtlDriver.name + ": " + reason)
	}
	r.stopped = reason != ""
	r.txStuckAt = pitTicks + rtlTxStuckMs/10
}
