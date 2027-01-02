// src/hwsummary.go -- What gooos found, shown above the first prompt.
//
// On a real machine the screen may be the only way to learn what is
// missing. Printed only after a Multiboot 2 boot, so that the screen in
// QEMU stays as it was.
//
// Design: impldoc/real_machine/01_boot_and_platform.md section 9.

package main

// hardwareSummary prints a few lines on the console and to the log.
func hardwareSummary() {
	screen := "VGA text"
	if fbActive {
		screen = utoa(uint64(bootFB.Width)) + "x" + utoa(uint64(bootFB.Height)) +
			", scale " + utoa(uint64(fbScale))
	}
	tick := "PIT"
	if tickFromLAPIC {
		tick = "local APIC"
	}
	summaryLine("Screen:   " + screen)
	summaryLine("CPUs:     " + utoa(uint64(numCoresOnline)) + " at " + utoa(tscPerUs) +
		" MHz (" + tscSource + "), tick from " + tick)

	usb := utoa(uint64(xhciCount)) + " controllers, " + utoa(uint64(usbKeyboards)) + " keyboards"
	if optNoUSB {
		usb = "off"
	}
	summaryLine("USB:      " + usb)

	switch {
	case activeNIC != nil:
		link := "no link yet"
		if mbps := activeNIC.linkMbps(); mbps != 0 {
			link = "link " + utoa(uint64(mbps)) + " Mb/s"
		}
		s := activeNIC.name
		if activeNIC == &rtlDriver {
			s += " XID " + hextoa(uint64(rtl.xid))
		}
		summaryLine("Network:  " + s + ", " + macToString(activeNIC.mac) + ", " + link)
		if !activeNIC.static {
			summaryLine("          run `dhcp` to get an address")
		}
	case rtlReason != "":
		summaryLine("Network:  RTL8125 not usable: " + rtlReason)
	case optNoNet:
		summaryLine("Network:  off")
	default:
		summaryLine("Network:  no supported chip")
	}
	summaryLine("`dmesg` shows the kernel log.")
	vgaConsolePrint("\n")
}

func summaryLine(s string) {
	vgaConsolePrint(s)
	vgaConsolePrint("\n")
	serialPrintln(s)
}
