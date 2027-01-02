# TODO: gooos on a real machine (GMKtec G10)

Branch: `real-machine-g10`. Design: [`impldoc/real_machine/`](impldoc/real_machine/00_overview.md).

This file is the single place for progress, changes to the design, and added
tasks. A commit is pushed after every finished task, or after two or three small
ones, whether or not the tree works at that point.

Legend: `[x]` done, `[ ]` open. "QEMU" means verified in QEMU; "G10" means that
only the real machine can verify it.

## 1. Design

- [x] 1.1 Design documents in `impldoc/real_machine/`
- [x] 1.2 This task list

## 2. Boot and platform

- [x] 2.1 Multiboot 2 header, copy of the boot information, defined CR0/CR4 (`boot.S`)
- [x] 2.2 Tag parser and kernel options (`src/bootinfo.go`), `grub.cfg` for UEFI
- [x] 2.3 Page allocator that follows the memory map (`src/memmap.go`, `src/vm.go`)
- [x] 2.4 MMIO window shared by all processes, write-combining (`src/mmio.go`)
- [x] 2.5 Kernel log in memory, UART detection (`src/klog.go`, `src/serial.go`)
- [x] 2.6 TSC calibration, tick source with local APIC fallback, PIC masks (`src/timing.go`)
- [x] 2.7 ACPI through RSDP/XSDT at any address (`src/acpi.go`)
- [x] 2.8 AP trampoline: caches, page attribute table, `nosmp`
- [x] 2.9 PCI: full scan, 64-bit BARs, capabilities
- [x] 2.10 Reporter for unexpected exceptions in the kernel
- [x] 2.11 `sys_klog`, `dmesg` built-in, hardware summary at the prompt

## 3. Screen

- [x] 3.1 Cell layer for all console writers (`src/screen.go`)
- [x] 3.2 Font and framebuffer drawing (`src/fbcon.go`, `src/font8x16.go`)
- [x] 3.3 Cursor for the editor

## 4. USB keyboard

- [x] 4.1 xHCI controller setup, rings, commands (`src/xhci.go`)
- [x] 4.2 Control transfers and enumeration (`src/usb.go`)
- [x] 4.3 HID boot keyboard, key repeat (`src/usb_kbd.go`)
- [x] 4.4 Hubs
- [x] 4.5 Hot plug, error recovery

## 5. Ethernet

- [x] 5.1 NIC abstraction, e1000 moved behind it (`src/nic.go`)
- [x] 5.2 RTL8125 register access, identification, MAC address (`src/rtl8125.go`)
- [x] 5.3 RTL8125 reset, MAC and PHY bring-up
- [x] 5.4 RTL8125 transmit, receive, link watch, recovery
- [x] 5.5 QEMU device model for the driver test (`scripts/qemu_rtl8125/`)

## 6. USB stick and documentation

- [x] 6.1 `scripts/make_usb.sh`: image, copy to a FAT32 stick, guarded write to a disk
- [x] 6.2 `docs/real_machine_usb_boot.md`: making the stick, firmware settings, first boot, reporting problems
- [x] 6.3 Link from `README.md`, update its feature table and limitations

## 7. Verification

- [x] 7.1 Existing test scripts, before and after
- [x] 7.2 `scripts/test_uefi_boot.sh` under OVMF
- [x] 7.3 RTL8125 driver against the device model

## 8. Only on the G10

- [ ] 8.1 Boots from USB, console on HDMI
- [ ] 8.2 All eight CPUs online, tick source
- [ ] 8.3 USB keyboard on each port
- [ ] 8.4 Ethernet: link, DHCP, ping, `wget`

## Changes from the design

- After a Multiboot 2 boot the kernel log scrolls on the screen until the shell
  starts, instead of the fixed rows of `vgaWriteLine`. The last line on the
  screen then shows where a boot stopped.
- The HPET's legacy replacement mode is switched off if the firmware left it on.
  In that mode IRQ0 comes from the HPET and not from the PIT.
- The tick check also rejects a tick that comes at a wrong rate.
- `ipv4Handle` accepts UDP for any address while the interface has none, because
  some DHCP servers send the offer to the offered address.
- RTL8125: the PCI configuration registers above 0xFF are reached through the
  chip's own CSI registers, and the one write to 0x108 (an error status) is left
  out.
- After a UEFI boot all IOAPIC entries and the local APIC's own interrupt sources
  are masked first, and PCI bridges get memory access and bus mastering.
- A panic message goes to the screen as well. It used to reach only the serial
  port, which the G10 does not have.

## Added tasks

- [x] A.1 `scripts/qemu_rtl8125/build.sh` and a test script for the RTL8125 model
- [x] A.2 Show panics of the TinyGo runtime on the screen
- [x] A.3 `scripts/test_memmap.sh`: host test of the memory map code

## Notes

- The G10's Ethernet chip has not been identified on the actual unit. The
  driver prints its XID; see [04_rtl8125_ethernet.md](impldoc/real_machine/04_rtl8125_ethernet.md).
- Results on 2027-01-02 (QEMU 8.2.2, no KVM):
  - `test_uefi_boot.sh`, `test_rtl8125.sh` and `test_memmap.sh` pass.
  - 31 existing test scripts give the same result as on master: 25 pass, and
    `test_preempt_kernel`, `test_preempt_user`, `test_goprobe_hmp`,
    `test_smp_basic`, `test_smp_shell_distribution` and `test_tcp_latetiming`
    fail in the same way before and after the change.
  - Not run: `test_smp_release_gate`, `test_goprobe_longrun`,
    `test_sleeptest_longrun`, `test_tcp_longidle`, `test_net_tap`.
