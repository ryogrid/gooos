# Running gooos on a real machine: overview

Target: **GMKtec G10** (NucBox G10), booted from a USB memory stick, running
entirely from RAM, with text output on HDMI, input from a USB keyboard, and
networking over the 2.5 GbE port. Wi-Fi is out of scope.

Progress, deviations from this design, and follow-up tasks are tracked in
[`TODO-REAL-MACHINE.md`](../../TODO-REAL-MACHINE.md).

| Document | Contents |
|---|---|
| [01_boot_and_platform.md](01_boot_and_platform.md) | UEFI boot through GRUB, boot information, memory map, MMIO mapping, ACPI, PCI, timers, other CPUs, kernel log |
| [02_framebuffer_console.md](02_framebuffer_console.md) | 80x25 console drawn into the UEFI framebuffer |
| [03_usb_keyboard.md](03_usb_keyboard.md) | xHCI host controller, hubs, HID boot keyboard |
| [04_rtl8125_ethernet.md](04_rtl8125_ethernet.md) | NIC abstraction and RTL8125 driver |
| [05_test_and_bringup.md](05_test_and_bringup.md) | What can be tested in QEMU, what only the G10 can show, first-boot procedure |

## 1. The machine

| Part | What the G10 has | Source | What gooos has on master |
|---|---|---|---|
| CPU | AMD Ryzen 5 3500U, 4 cores / 8 threads | User manual, p. 6 | SMP up to 17 CPUs, tried only in QEMU |
| Memory | 2 x DDR4 SO-DIMM | User manual | Uses the first 1 GiB, ignores the firmware memory map |
| Display | HDMI + DP + Type-C, Radeon Vega 8 | User manual | VGA text memory at `0xB8000` |
| USB | 2 x USB 3.2 (front), 1 x USB 2.0 and 1 full-function Type-C (rear) | User manual | None |
| Ethernet | Realtek `10ec:8125`, **revision 0x0c** | Reports from other G10 owners [1][2] | Intel e1000 as emulated by QEMU |
| Firmware | UEFI, version 1.04 in one report [2] | | Legacy BIOS boot |
| Serial port | None | | All diagnostics go to COM1 |

[1] home-assistant discussion 3417. [2] Qubes OS hardware compatibility report,
`GMKtec-Nucbox G10`, firmware 1.04. [3] Issue 26 of the hobby OS
ZeroAetherion/Aetherion, on a desktop board with the same PCI revision.

**About the Ethernet chip.** Marketing names and one owner's report say
RTL8125BG. The chip itself reports its generation in the `TxConfig` register
(the "XID"), and PCI revision 0x0c has been reported elsewhere for the later
**RTL8125D** (XID 0x688 or 0x689) [3]. That also fits the reports that
Linux 6.12, whose `r8169` lacks RTL8125D support, does not bind to the G10's
port. The driver therefore decides by XID at run time and covers the 8125A,
8125B, 8125BP and 8125D. None of this has been read from the actual target
unit yet.

## 2. What is missing, in one picture

```
 power-on                                                          new / changed
    |
 UEFI firmware --> GRUB (BOOTX64.EFI on the USB stick)                  [01]
                     |  multiboot2: memory map, framebuffer, ACPI RSDP
                     v
 boot.S  copies the boot information before paging is on                [01]
    |
 main()  memory map -> page allocator;  MMIO window;  TSC;  tick source [01]
    |                framebuffer console                                [02]
    |                ACPI MADT, all CPUs, PCI scan                      [01]
    |                xHCI -> hub -> HID keyboard ---> gooosKbdRing      [03]
    |                RTL8125 ---> activeNIC ---> ARP / IPv4 / TCP       [04]
    v
 shell, unchanged, loaded from the kernel image in RAM
```

Running from RAM needs no work: the file system and all user programs already
live in the kernel image, and nothing is read from the stick after GRUB has
loaded `kernel.bin`. The stick can be pulled once the shell appears.

## 3. Principles

1. **QEMU behaviour on master stays as it is.** A legacy BIOS boot with an
   e1000 and a PS/2 keyboard must pass the existing test scripts unchanged.
   The new code paths are chosen at run time from what the boot loader and the
   PCI bus report. No compile-time switch selects a machine.
2. **Poll, do not interrupt.** The xHCI and RTL8125 drivers run with device
   interrupts disabled and are polled by kernel threads on CPU 0. gooos already
   polls the e1000 receive ring and the keyboard ring that way. On a machine
   with no serial port, every interrupt-routing step (MSI, IOAPIC, ACPI `_PRT`)
   is another thing that can fail without a trace. The cost is up to 10 ms of
   key latency.
3. **Every wait is bounded.** No loop on a device register may run forever. A
   device that does not answer is reported and skipped, and boot goes on to the
   shell.
4. **Everything is visible on the screen.** Boot steps, a hardware summary, and
   fatal errors are drawn on the display. The kernel log is kept in memory and
   can be read with the shell command `dmesg`.
5. **Trouble can be isolated without rebuilding.** Kernel options in the GRUB
   menu turn off one subsystem at a time (section 4).
6. **Licences.** gooos is MIT. The RTL8125 driver is derived from OpenBSD's
   `if_rge.c` (ISC licence), whose notice is kept in the source file. Linux's
   `r8169` (GPL) is used only to cross-check facts about the hardware; no code
   is taken from it. The console font is Spleen 8x16 (BSD 2-Clause), notice
   kept.

## 4. Kernel options

Given on the `multiboot2` line in `grub.cfg`, and offered as menu entries.

| Option | Effect |
|---|---|
| `nosmp` | Do not start the other CPUs |
| `nousb` | Leave the USB controllers to the firmware |
| `nonet` | Do not touch the Ethernet controller |
| `net=1g` | Do not advertise 2.5 Gb/s |
| `tick=lapic` | Do not use the PIT interrupt; take the 100 Hz tick from the local APIC timer |

## 5. Out of scope

- Wi-Fi, Bluetooth, audio, NVMe, power management, ACPI AML.
- Memory above 1 GiB. The identity map, and with it every DMA buffer, stays
  within the first 1 GiB.
- Secure Boot. It has to be off.
- Keyboard layouts other than US. gooos maps scancodes to a US layout today.
- The 32-slot kernel-thread pool: after about 24 programs on more than one CPU
  the kernel stops with `KTHREAD POOL EXHAUSTED`. This is a known limitation of
  master and applies to the G10 as well. The menu entry with `nosmp` avoids it.
