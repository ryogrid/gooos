// src/timing.go -- Time base and choice of the 100 Hz tick source.
//
// The time stamp counter is calibrated against hardware that does not
// need interrupts, and gives delays that work anywhere. The tick is
// PIT IRQ0 through the 8259, as always, if it arrives. After a UEFI
// boot that legacy path may be dead; then CPU 0's local APIC timer
// drives the tick as well.
//
// Design: impldoc/real_machine/01_boot_and_platform.md section 6.

package main

// rdtsc reads the time stamp counter. Implemented in stubs.S.
//
//go:nosplit
//go:linkname rdtsc rdtsc
func rdtsc() uint64

const (
	pmTimerHz       = 3579545
	calibrateUs     = 10000
	tscPerUsDefault = 4000 // if nothing can be measured: too long, not too short
)

var (
	tscPerUs  = uint64(tscPerUsDefault)
	tscSource = "assumed"

	// tickFromLAPIC is true when CPU 0's local APIC timer does the work
	// of PIT IRQ0.
	tickFromLAPIC bool
)

// udelay waits at least us microseconds. Works with interrupts off.
func udelay(us uint64) {
	end := rdtsc() + us*tscPerUs
	for rdtsc() < end {
		gooosPause()
	}
}

// tscDeadline returns the TSC value us microseconds from now.
func tscDeadline(us uint64) uint64 {
	return rdtsc() + us*tscPerUs
}

// tscCalibrate measures the TSC frequency. Interrupts are off.
func tscCalibrate() {
	if v := tscMeasurePIT(); v != 0 {
		tscPerUs, tscSource = v, "PIT"
	} else if v := tscMeasurePM(); v != 0 {
		tscPerUs, tscSource = v, "PM timer"
	}
	serialPrintln("TSC: " + utoa(tscPerUs) + " MHz (" + tscSource + ")")
}

// tscPlausible rejects results no x86-64 CPU can have, which is what a
// missing timer looks like.
func tscPlausible(perUs uint64) uint64 {
	if perUs < 300 || perUs > 10000 {
		return 0
	}
	return perUs
}

// tscMeasurePIT times one countdown of PIT channel 2, whose output can
// be polled in port 0x61 bit 5.
func tscMeasurePIT() uint64 {
	const count = pitFreq * calibrateUs / 1000000
	saved := inb(0x61)
	outb(0x61, saved&^0x02|0x01) // gate on, speaker off
	outb(pitCmd, 0xB0)           // channel 2, low/high byte, mode 0
	outb(0x42, uint8(count&0xFF))
	outb(0x42, uint8(count>>8))
	start := rdtsc()
	end := start
	for inb(0x61)&0x20 == 0 {
		end = rdtsc()
		if end-start > 10000*calibrateUs {
			break
		}
	}
	end = rdtsc()
	outb(0x61, saved)
	return tscPlausible((end - start) / calibrateUs)
}

// tscMeasurePM times the same interval with the ACPI PM timer, a
// free-running counter of at least 24 bits.
func tscMeasurePM() uint64 {
	port := acpiPMTimerPort()
	if port == 0 {
		return 0
	}
	const ticks = pmTimerHz / (1000000 / calibrateUs)
	first := inl(port)
	start := rdtsc()
	for (inl(port)-first)&0xFFFFFF < ticks {
		if rdtsc()-start > 10000*calibrateUs {
			return 0
		}
	}
	return tscPlausible((rdtsc() - start) / calibrateUs)
}

// hpetDisableLegacy turns off the HPET's legacy replacement mode, in
// which IRQ0 comes from an HPET comparator instead of the PIT. Some UEFI
// firmware leaves it on.
func hpetDisableLegacy() {
	if acpiHPET == 0 || memRead32(acpiHPET+4) < 56 || memRead8(acpiHPET+40) != 0 {
		return
	}
	regs := mmioMap(memRead64(acpiHPET+44), 0x20, mmioUncached)
	if regs == 0 {
		return
	}
	config := mmioRead32(regs + 0x10)
	if config&2 != 0 {
		mmioWrite32(regs+0x10, config&^2)
		serialPrintln("HPET: legacy replacement turned off")
	}
}

// tickStart makes sure pitTicks advances at 100 Hz. Called with
// interrupts on, after pitInit and lapicEarlyInit.
func tickStart() {
	if !optTickLAPIC && tickPITWorks() {
		serialPrintln("TICK: PIT IRQ0")
		return
	}
	picMaskIRQ(0)
	tickFromLAPIC = true
	lapicTimerCalibrate()
	lapicTimerInit()
	serialPrintln("TICK: local APIC timer")
}

// tickPITWorks waits for PIT interrupts and checks that they come at
// roughly the programmed rate. The bounds are wide because an emulator
// on a busy host delivers them unevenly.
func tickPITWorks() bool {
	first := pitTicks
	limit := tscDeadline(200000)
	for pitTicks == first {
		if rdtsc() > limit {
			return false
		}
		gooosPause()
	}
	first = pitTicks
	start := rdtsc()
	for pitTicks-first < 4 {
		if rdtsc()-start > 400000*tscPerUs {
			return false
		}
		gooosPause()
	}
	return rdtsc()-start > 10000*tscPerUs
}

// timerTick is the work of one 100 Hz tick, whatever delivered it.
//
//go:nosplit
func timerTick() {
	pitTicks++
	// Keep polling fallback deterministic on SMP boots where IRQ1
	// never arrives after shell handoff. The event is fed into the
	// same ring buffer as the IRQ path, so the blocking stdin read
	// path stays unchanged.
	pollKeyboardFallback()
}
