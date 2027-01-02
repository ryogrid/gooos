// src/net.go -- Top-level networking orchestrator.
//
// Holds static IP configuration (QEMU slirp defaults), drives the RX
// dispatch goroutine that pulls completed frames off the receive ring
// and hands them to the Ethernet / ARP / IPv4 handlers, and exposes
// the `netInit` entry point invoked from main.go after driver setup.
//
// Phase 2 uses a simple poll-plus-yield RX loop; Phase 4 rewires the
// loop to wait on `rxSignalCh` from the e1000 ISR.

package main

import "runtime"

// Static IP configuration — matches the QEMU user-mode slirp defaults
// (guest = 10.0.2.15, gateway / DNS / TFTP server = 10.0.2.2).
//
// ourDNS is updated by the userspace DHCP client via sys_net_config;
// at boot it is zero until the client runs. No in-kernel DNS resolver
// uses it yet — it is exposed for userspace programs.
var (
	ourIP      uint32
	ourNetmask uint32
	ourGateway uint32
	ourDNS     uint32
)

// netInit configures the static address block, sends a gratuitous ARP
// so the gateway learns our binding, and spawns the RX dispatch
// goroutine.
//
// Must be called after a driver has set activeNIC. No-ops silently if no
// NIC was found.
func netInit() {
	if activeNIC == nil {
		return
	}

	// On a real network the address comes from the dhcp program.
	if activeNIC.static {
		ourIP = parseIPv4("10.0.2.15")
		ourNetmask = parseIPv4("255.255.255.0")
		ourGateway = parseIPv4("10.0.2.2")
	}

	serialPrintln("NET: initialized IP=" + ipToString(ourIP) +
		" gw=" + ipToString(ourGateway))

	arpSendGratuitous()

	// M4.2.{b,e}: net-service kthread spawns moved out of netInit
	// to netSpawnServices (called from main() after kschedSmokeRun)
	// so the M0 smoke test isn't perturbed by long-running kthreads
	// already on CPU 0's queue.
	//
	// §14 §3.8 / Step 4: the previous `if !runMinimalKthreads`
	// gate (M6 bisection facility from `6a5d0cb`) is dropped —
	// the kthread BSP-pin already provides the keyboard
	// correctness isolation. tcpInit's spawns run on BSP per
	// §14 U4.
	tcpInit()
}

// netSpawnServices spawns the long-running net kthreads
// (netRxLoop, udpEchoServer). Called from main() after the M0
// smoke test (if any) but before bspBootDone.
func netSpawnServices() {
	if activeNIC == nil {
		return
	}
	kschedInit() // idempotent
	// §14 U4: BSP-pinned net services (covered by kschedSpawn flag
	// clamp, but the explicit form documents intent).
	kschedSpawnAt("netRxLoop", netRxLoop, 0)
	serialPrintln("NET: RX dispatch kthread started")
	kschedSpawnAt("udpEcho", udpEchoServer, 0)
}

// netRxLoop drives the receive side. Simplest possible poller:
// drainRxRing, yield, repeat. No channel, no flag, no sti/hlt.
// Stays as a TinyGo goroutine pending M5 STW integration (§05).
func netRxLoop() {
	for {
		drainRxRing()
		nicWatch()
		statsInc(&netStats.NetRxLoopWakes) // counts iterations
		// M4.2.e: kthread context — kschedYield instead of
		// runtime.Gosched (H-01 hazard at task.Queue.Push).
		// Goroutine fallback retained for any pre-Route-C caller
		// (none currently — netInit spawns this as a kthread).
		if kschedRunning[cpuID()] != nil {
			kschedYield()
		} else {
			runtime.Gosched()
		}
	}
}

// drainRxRing consumes every DD-marked RX descriptor currently
// available and runs the Ethernet dispatcher on each frame.
func drainRxRing() {
	for {
		frame := activeNIC.receive()
		if frame == nil {
			return
		}
		statsInc(&netStats.NetRxFrames)
		statsInc(&netStats.RxPackets)
		statsAdd(&netStats.RxBytes, uint64(len(frame)))
		ethernetDispatch(frame)
	}
}

// ethernetDispatch runs one frame through frame parsing, the "for us"
// filter, and the EtherType switch. Called by netRxLoop for every RX
// frame; in Phase 3 the IPv4 case wires in.
func ethernetDispatch(frame []byte) {
	// Runt / oversize frames are dropped up front. The NIC already
	// rejects most malformed traffic, but the design doc specifies
	// explicit validation so RxDropped reflects the host policy.
	if len(frame) < ethernetMinRxFrame || len(frame) > ethernetMaxRxFrame {
		statsInc(&netStats.RxDropped)
		return
	}
	hdr, payload, ok := ethernetParse(frame)
	if !ok {
		statsInc(&netStats.RxDropped)
		return
	}
	if !isForUs(hdr.Dst) {
		statsInc(&netStats.RxDropped)
		return
	}
	switch hdr.EtherType {
	case etherTypeARP:
		arpHandle(hdr.Src, payload)
	case etherTypeIPv4:
		ipv4Handle(payload)
	default:
		statsInc(&netStats.RxUnknownEtherType)
	}
}

// nextHopIP returns the IP we actually ARP for when sending to `dst`:
// `dst` itself when it is on our subnet, else the configured gateway.
func nextHopIP(dst uint32) uint32 {
	if ourNetmask != 0 && (dst&ourNetmask) == (ourIP&ourNetmask) {
		return dst
	}
	return ourGateway
}

// netDiag prints the full network stack state to serial: link /
// MAC / IP / gateway, the live ARP cache, and every counter in
// netStats. Invoked once automatically ~5 s after netInit by a
// goroutine spawned from main.go.
func netDiag() {
	serialPrintln("=== Network Diagnostics ===")

	if activeNIC != nil {
		if activeNIC.linkMbps() != 0 {
			serialPrintln("Link: UP")
		} else {
			serialPrintln("Link: DOWN")
		}
	} else {
		serialPrintln("Link: (no NIC)")
	}
	serialPrintln("MAC: " + macToString(nicMAC()))
	serialPrintln("IP:  " + ipToString(ourIP))
	serialPrintln("GW:  " + ipToString(ourGateway))
	serialPrintln("DNS: " + ipToString(ourDNS))

	serialPrintln("ARP cache:")
	flags := arpLock.Acquire()
	any := false
	for i := 0; i < arpCacheSize; i++ {
		if arpCache[i].Used {
			line := "  " + ipToString(arpCache[i].IP) + " -> " +
				macToString(arpCache[i].MAC)
			arpLock.Release(flags)
			serialPrintln(line)
			flags = arpLock.Acquire()
			any = true
		}
	}
	arpLock.Release(flags)
	if !any {
		serialPrintln("  (empty)")
	}

	s := netStatsSnapshot()
	serialPrintln("TX: " + utoa(s.TxPackets) + " pkts, " + utoa(s.TxBytes) + " bytes")
	serialPrintln("RX: " + utoa(s.RxPackets) + " pkts, " + utoa(s.RxBytes) + " bytes")
	serialPrintln("RxDropped: " + utoa(s.RxDropped) +
		"  RxUnknownEtherType: " + utoa(s.RxUnknownEtherType))
	serialPrintln("ARP: hits=" + utoa(s.ArpHits) +
		" misses=" + utoa(s.ArpMisses) +
		" req=" + utoa(s.ArpRequestsSent) +
		" rep=" + utoa(s.ArpRepliesSent))
	serialPrintln("IPv4: ChecksumErr=" + utoa(s.ChecksumErr) +
		" FragmentsDropped=" + utoa(s.FragmentsDropped))
	serialPrintln("ICMP echo: " + utoa(s.IcmpEcho))
	serialPrintln("UDP: recv=" + utoa(s.UdpRecv) +
		" send=" + utoa(s.UdpSend) +
		" portUnreach=" + utoa(s.UdpPortUnreach))
	serialPrintln("Buf alloc fails: " + utoa(s.BufAllocFail))
	serialPrintln("RX pipeline: e1000IRQs=" + utoa(e1000IRQCount) +
		" idleParks=" + utoa(s.NetRxLoopWakes) +
		" netRxFrames=" + utoa(s.NetRxFrames) +
		" pitTicks=" + utoa(pitTicks))
	serialPrintln("Sched: afterTicksCalls=" + utoa(afterTicksCalls))
	// MARKER M7/M8/M9 summaries. N='1' if flag set, '0' otherwise.
	// All flag arrays, never counters (see kbdIRQSeen comment for why).
	wb := [4]byte{'0', '0', '0', '0'}
	pb := [4]byte{'0', '0', '0', '0'}
	for i := uint32(0); i < maxCPUs && i < 4; i++ {
		if wakeFirstSeen[i] != 0 {
			wb[i] = '1'
		}
		if kbdPumpCpuSeen[i] != 0 {
			pb[i] = '1'
		}
	}
	serialPrintln("wake:" + string(wb[:]) + " pump:" + string(pb[:]))
	if kbdIRQSeen != 0 {
		serialPrintln("kbdIRQ:seen")
	} else if kbdPollSeen != 0 {
		serialPrintln("kbdIRQ:poll")
	} else {
		serialPrintln("kbdIRQ:never")
	}
	if kbdRingDrops != 0 {
		serialPrintln("kbdRing:drops=" + utoa(uint64(kbdRingDrops)))
	}
	if runSleepAudit {
		sleepAuditDump()
	}
	tcpDiag()
	serialPrintln("=== end ===")
}

// sleepAuditDump prints the Sleep-3 audit counters (gated by
// runSleepAudit in src/preempt_config.go). Called from netDiag.
// See
// current_impl_2026_04_24/fix_plan_deferred_1_5/03_sleep_cross_cpu_channel_wakeup_audit.md
// for hypothesis-to-counter mapping.
func sleepAuditDump() {
	serialPrintln("=== Sleep Audit Dump ===")
	for i := uint32(0); i < 4 && i < maxCPUs; i++ {
		serialPrintln("cpu=" + utoa(uint64(i)) +
			" pushed=" + utoa(SchedTasksPushed[i]) +
			" pop_ok=" + utoa(SchedPopOk[i]) +
			" pop_nil=" + utoa(SchedPopNil[i]))
	}
	serialPrintln("lapicICRTimeouts=" + utoa(lapicICRTimeouts))
	serialPrintln("pitTicks=" + utoa(pitTicks))
	serialPrintln("afterTicksCalls=" + utoa(afterTicksCalls))
	// P03a Option D: dump the migrateAndPause trace ring.
	serialPrintln("migrateTrace head=" + utoa(uint64(migrateTraceHead)))
	var shown uint32
	for i := uint32(0); i < migrateTraceSize; i++ {
		e := &migrateTrace[i]
		if e.used == 0 {
			continue
		}
		resume := "pending"
		if e.used == 2 {
			resume = "resumeCPU=" + utoa(uint64(e.resumeCPU)) +
				" resumeTick=" + utoa(e.resumeTick)
		}
		serialPrintln("migrate[" + utoa(uint64(i)) + "]: src=" +
			utoa(uint64(e.srcCPU)) +
			" target=" + utoa(uint64(e.targetCPU)) +
			" pushTick=" + utoa(e.pushTick) +
			" " + resume)
		shown++
		if shown >= 16 {
			break
		}
	}
	serialPrintln("=== end Sleep Audit ===")
}
