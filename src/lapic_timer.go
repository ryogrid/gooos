// src/lapic_timer.go -- LAPIC timer calibration and per-CPU init.
//
// Calibrates the LAPIC timer against the PIT (already running at
// 100 Hz) on the BSP, then programs each CPU's LAPIC timer in
// periodic mode at the calibrated interval (~100 Hz).
//
// See impldoc/smp_kernel_lapic_and_ipi.md §3-4 for the design.

package main

import "unsafe"

// lapicTimerVector is the interrupt vector for the per-CPU LAPIC timer.
const lapicTimerVector = 0xFE

// lapicCalibratedInitCnt holds the calibrated initial count for
// 100 Hz (10 ms period). Set by lapicTimerCalibrate on the BSP,
// read by all APs.
var lapicCalibratedInitCnt uint32

// preemptBroadcastFirst is flipped when BSP first executes the
// preempt-broadcast path. Diagnostic marker for 2.3 investigation.
var preemptBroadcastFirst uint32
var preemptBroadcastCount uint32
var preemptSnap200Done uint32
var preemptSnap800Done uint32
var preemptProbeWarmupTicks uint32
var preemptStartupWarmupTicks uint32

// lapicTimerCalibrate measures the LAPIC timer decrement rate
// using the PIT tick (already running at 100 Hz) as a reference, or the
// time stamp counter when there is no PIT tick. Does nothing if the
// timer already runs as the tick source.
// Must be called on the BSP after pitInit() and lapicEarlyInit()
// (LAPIC MMIO must be mapped, interrupts must be enabled).
func lapicTimerCalibrate() {
	if lapicCalibratedInitCnt != 0 {
		return
	}
	// Divide configuration: value 0x03 = divide by 16.
	lapicWrite(lapicRegTimerDivCfg, 0x03)

	// Mask the LAPIC timer during calibration so it doesn't fire.
	// One-shot mode, masked, vector 0xFE.
	lapicWrite(lapicRegLVTTimer, 0x00010000|uint32(lapicTimerVector))

	// Start the LAPIC timer at max count.
	lapicWrite(lapicRegTimerInitCnt, 0xFFFFFFFF)

	if !tickFromLAPIC {
		// Wait for exactly one PIT tick (~10 ms).
		// Use hlt() between iterations so PIT IRQ can fire.
		t0 := pitTicks
		for pitTicks == t0 {
			hlt()
		}
	} else {
		udelay(10000)
	}

	// Read how far the LAPIC timer counted down.
	current := lapicRead(lapicRegTimerCurrCnt)
	elapsed := uint32(0xFFFFFFFF) - current

	// Stop the calibration timer.
	lapicWrite(lapicRegTimerInitCnt, 0)

	lapicCalibratedInitCnt = elapsed

	serialPrintln("LAPIC timer: " + utoa(uint64(elapsed)) + " ticks/10ms")
}

// lapicTimerInit programs this CPU's LAPIC timer in periodic
// mode using the BSP-calibrated initial count. Must be called
// after lapicTimerCalibrate has run on the BSP.
func lapicTimerInit() {
	// Divide configuration: same as calibration (divide by 16).
	lapicWrite(lapicRegTimerDivCfg, 0x03)

	// LVT Timer: periodic mode (bit 17), vector 0xFE, unmasked.
	lapicWrite(lapicRegLVTTimer, 0x00020000|uint32(lapicTimerVector))

	// Initial count: calibrated ticks per 10 ms = 100 Hz.
	lapicWrite(lapicRegTimerInitCnt, lapicCalibratedInitCnt)
}

// handleLAPICTimer is the per-CPU LAPIC timer handler (vector 0xFE).
// Sets the wantReschedule flag so the scheduler yields on the next
// opportunity, and sends LAPIC EOI. When preemptEnabled, additionally
// drives feature 2.1 (preempt IPI broadcast to APs for kernel-
// goroutine preemption) and feature 2.2 (user-process SIGALRM
// delivery — BSP self-delivery via iretq-frame rewrite when a Ring-3
// user goroutine is on BSP, plus quantum-counter accounting for
// every online CPU).
//
//go:nosplit
func handleLAPICTimer(vector uint64) {
	idx := cpuID()
	if tickFromLAPIC && idx == 0 {
		timerTick()
	}
	perCPUBlocks[idx].WantReschedule = 1
	if preemptEnabled && !runSMPProbeShellTest && idx == 0 && preemptPhaseIsOperational() {
		// Keep startup deterministic: defer preempt fanout briefly after
		// userspace handoff so shell bootstrap can reach prompt/input state.
		if preemptStartupWarmupTicks < 150 {
			preemptStartupWarmupTicks++
			lapicSendEOI()
			return
		}
		if runSMPShellPreemptProbe && preemptProbeWarmupTicks < 100 {
			preemptProbeWarmupTicks++
			lapicSendEOI()
			return
		}
		for i := uint32(0); i < uint32(numCoresOnline); i++ {
			maybeSignalUserPreempt(i)
		}
		if preemptBroadcastFirst == 0 {
			preemptBroadcastFirst = 1
		}
		preemptBroadcastCount++
		if runSMPShellPreemptProbe {
			if preemptBroadcastCount >= 200 && preemptSnap200Done == 0 {
				preemptSnap200Done = 1
			}
			if preemptBroadcastCount >= 800 && preemptSnap800Done == 0 {
				preemptSnap800Done = 1
			}
		}
		broadcastPreemptIPI()
		// BSP fast-path: if a Ring-3 user goroutine is running on BSP
		// now, attempt signal delivery via in-place iretq-frame rewrite.
		framePtr := lastFramePtrs[idx]
		if framePtr != 0 {
			frame := (*SyscallFrame)(unsafe.Pointer(framePtr))
			if frame.CS&3 == 3 {
				_ = maybeDeliverSignal(frame)
			}
		}
	}
	lapicSendEOI()
}
