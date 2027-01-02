// src/nic.go -- The network interface in use.
//
// ARP, IPv4, UDP and the socket layer send through nicTransmit and do
// not know which chip is behind it. There is one interface: the e1000 if
// QEMU has one, otherwise an RTL8125.
//
// Design: impldoc/real_machine/04_rtl8125_ethernet.md section 1.

package main

// nicDriver is what a driver provides. The functions run with interrupts
// on, except transmit, which runs under nicLock.
type nicDriver struct {
	name string
	mac  [6]byte

	// static is true if QEMU's user network is assumed behind the
	// interface; its fixed address is set at boot.
	static bool

	transmit func(frame []byte) bool
	receive  func() []byte // one frame without its CRC, or nil
	linkMbps func() uint32 // 0: no link
	watch    func()        // once a second from netRxLoop, may be nil
}

var (
	activeNIC *nicDriver // nil: no usable interface

	// nicLock protects the transmit ring: programs send from every CPU.
	// Leaf lock.
	nicLock Spinlock

	nicWatchAt uint64
	nicLastUp  bool
)

// nicMAC returns the station address, all zero without an interface.
func nicMAC() [6]byte {
	if activeNIC == nil {
		return [6]byte{}
	}
	return activeNIC.mac
}

// nicTransmit sends one Ethernet frame. Returns false if it was not
// queued.
func nicTransmit(frame []byte) bool {
	nic := activeNIC
	if nic == nil {
		return false
	}
	flags := nicLock.Acquire()
	ok := nic.transmit(frame)
	nicLock.Release(flags)
	if ok {
		statsInc(&netStats.TxPackets)
		statsAdd(&netStats.TxBytes, uint64(len(frame)))
	}
	return ok
}

// nicWatch reports link changes and lets the driver look after its chip.
// Called from netRxLoop on every turn; acts once a second.
func nicWatch() {
	if pitTicks < nicWatchAt {
		return
	}
	nicWatchAt = pitTicks + 100
	nic := activeNIC
	if nic.watch == nil {
		return
	}
	nic.watch()
	mbps := nic.linkMbps()
	if up := mbps != 0; up != nicLastUp {
		nicLastUp = up
		if up {
			serialPrintln(nic.name + ": link up, " + utoa(uint64(mbps)) + " Mb/s")
			arpSendGratuitous()
		} else {
			serialPrintln(nic.name + ": link down")
		}
	}
}
