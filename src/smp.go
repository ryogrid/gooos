// src/smp.go -- Symmetric Multi-Processing: AP discovery and boot.
//
// Counts Application Processors via ACPI MADT (acpi.go), copies a real-mode
// trampoline below 1 MiB, and boots APs with the INIT-SIPI-SIPI
// sequence via Local APIC inter-processor interrupts.

package main

import "unsafe"

// Local APIC constants.
const (
	lapicBase    = uintptr(0xFEE00000) // Default LAPIC MMIO base address
	lapicRegID   = uintptr(0x020)      // APIC ID register (bits 24-31)
	lapicRegTPR  = uintptr(0x080)      // Task Priority Register
	lapicRegEOI  = uintptr(0x0B0)      // End-of-Interrupt register
	lapicRegISR  = uintptr(0x100)      // In-Service Register (8 x 32 bits, 16 bytes apart)
	lapicRegSVR  = uintptr(0x0F0)      // Spurious Interrupt Vector Register
	lapicRegICRL = uintptr(0x300)      // Interrupt Command Register (low)
	lapicRegICRH = uintptr(0x310)      // Interrupt Command Register (high)
	lapicRegLVT0 = uintptr(0x350)      // LVT LINT0 register
	lapicRegLVT1 = uintptr(0x360)      // LVT LINT1 register
	lapicRegLVTT = uintptr(0x330)      // LVT Thermal register
	lapicRegLVTP = uintptr(0x340)      // LVT Performance Counter register
	lapicRegLVTE = uintptr(0x370)      // LVT Error register

	// LAPIC timer registers (SMP v2).
	lapicRegLVTTimer     = uintptr(0x320) // LVT Timer register
	lapicRegTimerInitCnt = uintptr(0x380) // Timer initial count
	lapicRegTimerCurrCnt = uintptr(0x390) // Timer current count (read-only)
	lapicRegTimerDivCfg  = uintptr(0x3E0) // Timer divide configuration

	// Page table flags for MMIO (uncacheable).
	pagePCD = uintptr(1 << 4) // Page Cache Disable
	pagePWT = uintptr(1 << 3) // Page Write-Through
)

// Trampoline layout constants (must match trampoline.S).
const (
	trampPhys    = uintptr(0x8000) // Physical address where trampoline is copied
	trampSIPIVec = 0x08            // SIPI vector = trampPhys / 0x1000

	// Data area offsets from trampPhys.
	trampOffPML4    = uintptr(0xF28)
	trampOffEntry64 = uintptr(0xF30)
	trampOffStacks  = uintptr(0xF38)
	trampOffCounter = uintptr(0xF40)
)

// IPI command values for ICR Low register.
const (
	// Destination shorthand: all excluding self (bits 19:18 = 11).
	// Level: assert (bit 14).
	icrINIT = uint32(0x000C4500) // INIT IPI (delivery mode 101)
	icrSIPI = uint32(0x000C4600) // Startup IPI (delivery mode 110)
)

const smpMaxAPs = 16

// gdtReady is set to 1 by the BSP after gdtInit completes.
// APs spin on this before calling gdtInitPerCPU so they see
// a fully populated gdtTable template.
var gdtReady uint32

// bspBootDone is set to 1 by the BSP after the full boot
// sequence completes (services running, filesystem populated).
// APs spin on this before entering the scheduler.
var bspBootDone uint32

// numCoresOnline is the count of CPUs that successfully booted.
// Set by smpInit after the AP wait loop completes. Referenced by
// the patched TinyGo runtime (runtime_gooos.go) via
// `//go:extern main.numCoresOnline` so schedulerWake's IPI
// broadcast knows how many APs exist.
var numCoresOnline uint32 = 1

// apStacks holds per-AP stack top pointers. The trampoline indexes
// into this array using the atomically claimed AP index.
var apStacks [smpMaxAPs]uintptr

// trampolineStartAddr returns address of the trampoline code blob in .rodata.
//
//go:linkname trampolineStartAddr trampolineStartAddr
func trampolineStartAddr() uintptr

// trampolineEndAddr returns address past the trampoline code blob.
//
//go:linkname trampolineEndAddr trampolineEndAddr
func trampolineEndAddr() uintptr

// apEntryAddr returns address of the apEntry Go function.
//
//go:linkname apEntryAddr apEntryAddr
func apEntryAddr() uintptr

// lapicRead reads a 32-bit Local APIC register via MMIO.
//
//go:nosplit
func lapicRead(reg uintptr) uint32 {
	return mmioRead32(lapicBase + reg)
}

// lapicWrite writes a 32-bit Local APIC register via MMIO.
//
//go:nosplit
func lapicWrite(reg uintptr, val uint32) {
	mmioWrite32(lapicBase+reg, val)
}

// lapicSendEOI signals end-of-interrupt to the Local APIC.
// Must be called at the end of every LAPIC-routed interrupt handler.
//
//go:nosplit
func lapicSendEOI() {
	lapicWrite(lapicRegEOI, 0)
}

// lapicInService reports whether this CPU's local APIC delivered the
// interrupt that is being handled, in which case it waits for an EOI.
// Interrupts from the 8259 do not show up there.
//
//go:nosplit
func lapicInService(vector uint64) bool {
	reg := lapicRegISR + uintptr(vector/32)*16
	return lapicRead(reg)>>(vector%32)&1 != 0
}

func lapicAnyInService() bool {
	for i := uintptr(0); i < 8; i++ {
		if lapicRead(lapicRegISR+i*16) != 0 {
			return true
		}
	}
	return false
}

// restoreBSPVirtualWire reasserts BSP-side PIC pass-through after late
// boot transitions. On affected SMP boots, keyboard IRQ1 can stop
// arriving once the shell reaches ShellReady and AP release begins even
// though the original boot-time LAPIC/PIC setup succeeded. Rewriting the
// BSP's virtual-wire state here is deterministic and low-risk: BSP keeps
// ExtINT on LINT0, NMI on LINT1, and the PIC masks as set by pic.go.
func restoreBSPVirtualWire() {
	lapicWrite(lapicRegLVT0, 0x00000700) // ExtINT, unmasked
	lapicWrite(lapicRegLVT1, 0x00000400) // NMI, unmasked
	picWriteMasks()
}

// lapicWaitICR spins until the ICR delivery status bit (12) is idle,
// with a bounded iteration cap. Nosplit because callers run from ISR
// context (pitWakeAPs → handleTimer, broadcastPreemptIPI → handleLAPICTimer).
//
// The previous unbounded spin could freeze the ISR if the LAPIC
// delivery stalled for any reason (emulation corner, hardware quirk);
// a hung PIT ISR would in turn freeze afterTicks, the shell, and every
// other kernel goroutine. A dropped IPI is recoverable because the
// next PIT tick will retry; a hung ISR is not. 65_536 MMIO reads take
// a few hundred microseconds at QEMU rates — far below the 10 ms PIT
// period — so the bound is safe.
//
//go:nosplit
func lapicWaitICR() {
	for i := 0; i < 65536; i++ {
		if lapicRead(lapicRegICRL)&(1<<12) == 0 {
			return
		}
	}
	// Timeout: give up, let the next caller retry.
	// P03 audit (gated counter in src/percpu.go): bump so
	// sleepAuditDump can report IPI delivery stalls.
	if runSleepAudit {
		lapicICRTimeouts++
	}
}

// lapicEnableMMIO puts this CPU's local APIC into the mode gooos uses:
// enabled, with memory-mapped registers at the default address. Firmware
// may leave it in x2APIC mode, where those registers do not work. That
// mode can only be left through the disabled state.
//
//go:nosplit
func lapicEnableMMIO() {
	const (
		ia32APICBase = 0x1B
		apicEnable   = uint64(1 << 11)
		apicX2       = uint64(1 << 10)
		apicBSP      = uint64(1 << 8)
	)
	v := rdmsr(ia32APICBase)
	want := v&apicBSP | uint64(lapicBase) | apicEnable
	if v == want {
		return
	}
	if v&apicX2 != 0 {
		wrmsr(ia32APICBase, v&apicBSP|uint64(lapicBase))
	}
	wrmsr(ia32APICBase, want)
}

// lapicEarlyInit maps and enables the BSP's local APIC and lets the 8259
// through LINT0. Runs before interrupts are enabled: after a UEFI boot
// LINT0 may be masked, and no timer tick would arrive.
func lapicEarlyInit() {
	lapicEnableMMIO()

	// Identity-mapped and uncacheable. 0xFEE00000 is above the 1 GiB
	// boot identity map, so a 4 KiB mapPage is required. newProcPML4
	// copies the PDP[3] entry into child processes.
	mapPage(lapicBase, lapicBase, pagePresent|pageWrite|pagePCD|pagePWT)

	// Software-enable first: while the APIC is disabled, the LVT mask
	// bits cannot be cleared on real hardware.
	svr := lapicRead(lapicRegSVR)
	lapicWrite(lapicRegSVR, svr|(1<<8)|0xFF)
	lapicWrite(lapicRegTPR, 0)

	// Firmware may have left its own timer running and an interrupt of
	// it unacknowledged.
	const masked = 1 << 16
	lapicWrite(lapicRegLVTTimer, masked)
	lapicWrite(lapicRegTimerInitCnt, 0)
	lapicWrite(lapicRegLVTT, masked)
	lapicWrite(lapicRegLVTP, masked)
	lapicWrite(lapicRegLVTE, masked)
	for i := 0; i < 256 && lapicAnyInService(); i++ {
		lapicSendEOI()
	}

	lapicWrite(lapicRegLVT0, 0x00000700) // ExtINT, unmasked
	lapicWrite(lapicRegLVT1, 0x00000400) // NMI, unmasked
}

// smpInit counts APs, boots them via INIT-SIPI-SIPI, and reports
// the total core count on VGA and serial.
func smpInit() {
	// The LAPIC was mapped and enabled by lapicEarlyInit.
	bspID := lapicRead(lapicRegID) >> 24
	serialPrintln("SMP: BSP APIC ID=" + utoa(uint64(bspID)))

	// Try ACPI MADT to learn expected AP count.
	expectedAPs := acpiCountAPs(bspID)
	if expectedAPs > 0 {
		serialPrintln("SMP: MADT reports " + utoa(uint64(expectedAPs)) + " APs")
	} else {
		serialPrintln("SMP: MADT not found, using broadcast")
	}

	if optNoSMP || !memRangeAvailable(trampPhys, pageSize) {
		if optNoSMP {
			serialPrintln("SMP: other CPUs not started (nosmp)")
		} else {
			serialPrintln("SMP: other CPUs not started, page 0x8000 is reserved")
		}
		smpReport(1)
		return
	}

	serialPrintln("SMP: starting the other CPUs")

	// Copy trampoline blob to physical address 0x8000.
	src := trampolineStartAddr()
	size := trampolineEndAddr() - src
	for i := uintptr(0); i < size; i++ {
		*(*byte)(unsafe.Pointer(trampPhys + i)) = *(*byte)(unsafe.Pointer(src + i))
	}

	// Allocate per-AP stacks (4 KiB each, stack grows down).
	for i := 0; i < smpMaxAPs; i++ {
		page := allocPage()
		apStacks[i] = page + pageSize
	}

	// Patch trampoline data area.
	*(*uint32)(unsafe.Pointer(trampPhys + trampOffPML4)) = uint32(readCR3() &^ 0xFFF)
	*(*uint64)(unsafe.Pointer(trampPhys + trampOffEntry64)) = uint64(apEntryAddr())
	*(*uint64)(unsafe.Pointer(trampPhys + trampOffStacks)) = uint64(uintptr(unsafe.Pointer(&apStacks[0])))
	*(*uint32)(unsafe.Pointer(trampPhys + trampOffCounter)) = 0

	// ---- INIT-SIPI-SIPI sequence ----

	// Send INIT IPI to all APs (broadcast, all excluding self).
	lapicWaitICR()
	lapicWrite(lapicRegICRL, icrINIT)

	// Wait 10 ms (2 PIT ticks at 100 Hz, gives margin).
	initTarget := pitTicks + 2
	for pitTicks < initTarget {
		hlt()
	}

	// Send first SIPI with trampoline vector.
	lapicWaitICR()
	lapicWrite(lapicRegICRL, icrSIPI|trampSIPIVec)

	// Wait 200 µs.
	udelay(200)

	// Send second SIPI (retry per Intel spec).
	lapicWaitICR()
	lapicWrite(lapicRegICRL, icrSIPI|trampSIPIVec)

	// Wait for APs with adaptive timeout: reset deadline each time a
	// new AP comes online, so we do not wait the full timeout if all
	// APs are already up.
	deadline := pitTicks + 10 // 100 ms initial timeout
	lastCount := uint32(0)
	for pitTicks < deadline {
		count := *(*uint32)(unsafe.Pointer(trampPhys + trampOffCounter))
		if count != lastCount {
			lastCount = count
			deadline = pitTicks + 5 // 50 ms after each new AP
		}
		if expectedAPs > 0 && int(lastCount) >= expectedAPs {
			break
		}
		hlt()
	}

	apCount := *(*uint32)(unsafe.Pointer(trampPhys + trampOffCounter))
	smpReport(uint64(apCount) + 1) // +1 for BSP
}

func smpReport(totalCores uint64) {
	numCoresOnline = uint32(totalCores)
	msg := "SMP: " + utoa(totalCores) + " cores online"
	vgaWriteLine(19, msg)
	serialPrintln(msg)
}

// apEntry is the 64-bit entry point for each AP, called from trampoline.
// Outputs "AP N online" to serial using only port I/O (no heap allocation)
// and halts forever.
//
//export apEntry
func apEntry(apIndex uint64) {
	// Initialize per-CPU storage for this AP before any per-CPU access.
	percpuInitAP(apIndex)

	// Same page attribute table as the BSP before anything can write to
	// the framebuffer, and a usable local APIC.
	patInit()
	lapicEnableMMIO()

	// Wait for BSP to finish gdtInit (populates canonical gdtTable
	// entries that gdtInitPerCPU copies from). gooosPause() provides
	// an x86 pipeline hint and acts as a compiler barrier to prevent
	// loop elision.
	for gdtReady == 0 {
		gooosPause()
	}

	// Load per-CPU GDT + TSS for this AP.
	gdtInitPerCPU(int(apIndex) + 1)

	// Load the IDT on this AP. Each CPU has its own IDTR, and an
	// AP starts with IDTR = {base=0, limit=0xFFFF} (x86 reset
	// default). Without this, any exception on the AP triple-faults
	// because the CPU reads a zero-filled descriptor from address 0
	// — the root cause of the Ring-3 iretq triple-fault investigated
	// in M4 (impldoc/smp_m4_ring3_fault.md, evidence in
	// tmp/m4_qemu.log: "IDT=     0000000000000000 0000ffff").
	idtLoadAP()

	// Enable this AP's LAPIC (software-enable bit + spurious vector).
	// The BSP does this in smpInit; APs must do it themselves.
	svr := lapicRead(lapicRegSVR)
	lapicWrite(lapicRegSVR, svr|(1<<8)|0xFF)
	// Latch APICID only after LAPIC software-enable. Capturing earlier
	// (inside percpuInitAP) can read as 0 on some boots, which then
	// makes wakeup/preempt IPI send paths skip this AP forever.
	percpuLatchAPICIDCurrent()

	// Wait for BSP to finish LAPIC timer calibration.
	for lapicCalibratedInitCnt == 0 {
		gooosPause()
	}
	// Enable the AP's LAPIC timer. Prior concern (M2-4 Deferred in
	// TODO_SMP4.md) was that handleLAPICTimer's AP path could hit
	// a non-nosplit call or lock contention during BSP's late
	// boot. As of the preempt-phase-gating work in
	// current_impl_2026_04_24/03_smp_preempt_phase_gating.md, the
	// AP branch of handleLAPICTimer only sets
	// `perCPUBlocks[idx].WantReschedule = 1` and sends EOI — both
	// are //go:nosplit and lock-free. AP preempt fanout (vector
	// 0xFB) remains BSP-broadcast-only under the phase gate, so
	// enabling the AP timer here gives each AP an independent
	// 100 Hz tick that drives local reschedule flags without
	// adding new cross-CPU lock pressure. B2 per TODO_FIX.md.
	lapicTimerInit()

	// Per-AP "online" chatter races heavily under SMP and tends to
	// obscure the later shell/autorun diagnostics. The BSP summary
	// line ("SMP: N cores online") remains the authoritative signal.

	// Wait for BSP to complete its full boot sequence.
	for bspBootDone == 0 {
		gooosPause()
	}
	// Re-latch APICID once more after BSP boot completion. Early bring-up
	// reads can transiently return 0 on some boots.
	percpuLatchAPICIDCurrent()

	// Mask AP-side LINT0/LINT1. BSP keeps PIC pass-through on LINT0;
	// APs must not accept ExtINT/NMI through local LINT lines or
	// legacy PIC IRQ routing becomes flaky.
	*(*uint32)(unsafe.Pointer(uintptr(0xFEE00350))) = 0x10000 // LVT LINT0
	*(*uint32)(unsafe.Pointer(uintptr(0xFEE00360))) = 0x10000 // LVT LINT1

	// Enter the TinyGo scheduler loop on this AP.
	sti()
	markAPSchedulerEntered()
	apSchedulerEntry()

	// Safety net.
	for {
		hlt()
	}
}

// apSchedulerEntry was the AP entry into TinyGo's apScheduler.
// M5.2 (scheduler=none): runtime.apScheduler doesn't exist
// without a goroutine scheduler. Replace with the gooos kthread
// scheduler loop directly.
//
// §14 invariant U2: under uniprocessorKernel the gooos kernel
// runs as a uniprocessor on BSP. APs idle in `sti; hlt;` until
// they receive a Ring-3 dispatch IPI (mechanism is M7 future
// work). The previous `kschedLoop()` call is preserved as a
// comment so a future `git revert` of the §14 commit restores
// the SMP kernel scheduler in one diff.
func apSchedulerEntry() {
	// §15 §3.2 / §16 Step 3: M7 dispatch path. When userspaceSMP
	// is true, APs run the Ring-3-only dispatcher and consume
	// from kschedQueuesRing3[cpuID()]. Service kthreads stay
	// BSP-only per R1+R2; this loop never pops from the
	// service tier.
	if userspaceSMP {
		kschedLoopRing3Only(cpuID())
		return
	}
	if uniprocessorKernel {
		// M6: AP kernel-mode idle. Per-CPU LAPIC timer continues
		// to fire (initialised in apEntry); handlePreemptIPI
		// short-circuits because kschedRunning[c]==nil. Any IPI
		// (wakeup, freeze) wakes the CPU; without work to do,
		// it loops back into hlt.
		for {
			sti()
			hlt()
		}
	}
	kschedLoop()
}
