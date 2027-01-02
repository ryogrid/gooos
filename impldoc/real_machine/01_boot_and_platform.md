# Boot and platform

## 1. Boot path

The stick carries one FAT32 EFI system partition:

```
/EFI/BOOT/BOOTX64.EFI     GRUB for x86_64-efi, modules built in
/boot/gooos/grub.cfg      menu
/boot/gooos/kernel.bin    the kernel
```

UEFI firmware starts `\EFI\BOOT\BOOTX64.EFI` from removable media without any
boot entry. GRUB loads the kernel with its `multiboot2` command, leaves boot
services, and enters the kernel in 32-bit protected mode with paging off. That
is the state `_start` in `boot.S` already expects.

`kernel.bin` carries two headers:

- **Multiboot 1**, unchanged, for the BIOS ISO and for `qemu -kernel`.
- **Multiboot 2**, new, with a framebuffer request tag (any size, 32 bits per
  pixel). Under UEFI, Multiboot 2 is needed because only it passes the ACPI
  RSDP, which UEFI machines do not leave in the legacy BIOS areas.

`grub/grub.cfg` (the ISO) keeps the Multiboot 1 entry as the default on BIOS
and uses Multiboot 2 on UEFI.

## 2. Boot information (`boot.S`, `src/bootinfo.go`)

GRUB may place the information structure anywhere below 4 GiB, which can be
outside the 1 GiB identity map. `_start` therefore copies it before paging is
turned on, while physical addresses are still used directly:

1. Save `EAX` (magic) to `boot_magic`.
2. If it is `0x36D76289`, copy `min(total_size, 32 KiB)` bytes from `EBX` to
   `boot_info` in `.bss`.

`bootInfoParse()` then walks the tags without allocating:

| Tag | Use |
|---|---|
| 1 command line | kernel options |
| 6 memory map | page allocator |
| 8 framebuffer | console |
| 14 / 15 ACPI RSDP | ACPI tables |

If the magic is the Multiboot 1 value, everything stays at the defaults that
describe today's behaviour: memory from the end of the kernel to 1 GiB, VGA
text, RSDP search in the BIOS areas.

`_start` also stops relying on the state firmware leaves behind: `CR4` is
written as a whole (only PAE set) instead of being ORed, and `CR0` loses WP,
CD and NW. Firmware may leave SMEP/SMAP or write protection on, and the kernel
writes to user pages through their user addresses.

## 3. Memory map (`src/memmap.go`, `src/vm.go`)

On master `allocPage` hands out pages upward from the end of the kernel without
asking whether they are RAM. Firmware on AMD machines commonly reserves areas in
low memory (boot logs of Ryzen systems often show some around 155-162 MiB), well
inside the range gooos walks through.

- Usable regions are the *available* entries of the memory map, clipped to
  [end of kernel, 1 GiB) and to page boundaries, minus the parts that any other
  entry overlaps. At most 32 regions are kept.
- The bump allocator walks the region list. `allocPagesContig(n)` skips to the
  next region in which `n` pages fit.
- When no region is left, the kernel stops with a message on the screen instead
  of handing out a bad address.
- Without a memory map there is a single region up to 1 GiB, as on master.

The AP trampoline needs the page at `0x8000`. If the map does not list it as
available, the other CPUs are not started, and the reason is logged.

## 4. MMIO window (`src/mmio.go`)

Device registers and the framebuffer may be anywhere in the physical address
space, including above 4 GiB. User programs occupy 1-2 GiB of every process's
address space, so a plain identity mapping can collide with them, and a mapping
made in one page table is missing in the others.

- Virtual window: PML4 slot 1 (`0x80_0000_0000`), supervisor only.
- The PDP page under that slot is allocated once at boot. `newProcPML4` copies
  the slot's entry into each process, so mappings made later are visible
  everywhere. `freeProcPML4` skips the slot.
- `mmioMap(phys, size, mode)` bumps a pointer inside the window and maps 4 KiB
  pages. There is no unmap.
- Modes: uncached (registers), write-back (ACPI tables), write-combining
  (framebuffer). Write-combining needs the page attribute table: entry 4 is set
  to WC on every CPU before that CPU can touch the framebuffer. Entries 0-3
  keep their reset values, so existing mappings do not change.

The local APIC, IOAPIC and e1000 mappings stay where they are.

## 5. ACPI (`src/acpi.go`)

Only static tables are read. The RSDP comes from the boot information if
present, otherwise from the existing BIOS-area search. Revision 2 and later use
the XSDT (64-bit pointers), otherwise the RSDT. Tables outside the identity map
go through the MMIO window. Table checksums are verified, and a table with a bad
checksum is logged and skipped.

| Table | Use |
|---|---|
| MADT (`APIC`) | number of enabled CPUs, as today |
| FADT (`FACP`) | ACPI PM timer port, a second time reference |

## 6. Time

`src/timing.go` calibrates the TSC and provides `udelay` and deadlines that
work with interrupts off. Reference, in this order: PIT channel 2 polled
through port `0x61`; the ACPI PM timer; an assumed 4 GHz, which makes delays too
long rather than too short.

**Tick source.** The kernel needs a 100 Hz tick before it starts the other
CPUs, and `hlt` loops hang if it never comes. On master it is PIT IRQ0 through
the 8259 and LINT0 of CPU 0. Whether that legacy path works after a UEFI boot
depends on the firmware. So:

1. Map the local APIC early and program LINT0 as ExtINT before the first wait.
2. Enable interrupts and watch `pitTicks` for up to 100 ms, timed by the TSC.
3. If it does not move, or `tick=lapic` is given: mask IRQ0, calibrate the
   local APIC timer against the TSC, and let CPU 0's timer interrupt do the
   work of the PIT handler as well.

If the firmware left the APIC in x2APIC mode, it is switched back to xAPIC
mode, because gooos uses the MMIO registers.

**PIC masks.** Master unmasks all 16 legacy interrupts. On a real machine a
device that firmware left active can hold one of those level-triggered lines,
and the default handler cannot quiet it, which is an endless interrupt storm.
Only IRQ0, IRQ1, the cascade, and the e1000's line are unmasked now.

## 7. Other CPUs (`src/trampoline.S`, `src/smp.go`)

- INIT leaves the cache-disable bits of `CR0` (`CD`, `NW`) as the firmware had
  them, and the trampoline ORs into `CR0`. A CPU that was parked with caches off
  would stay that way and run many times slower, which QEMU does not show. The
  trampoline now clears both bits instead of relying on the firmware.
- Each AP loads the page attribute table before entering the scheduler.
- `nosmp` skips the whole sequence.

## 8. PCI (`src/pci.go`)

- The scan records all functions (vendor, device, class, revision) instead of
  stopping at the first e1000. Configuration access stays with ports
  `0xCF8`/`0xCFC`; only the first 256 bytes are needed.
- New helpers: 64-bit BARs, capability search, switching a device to power state
  D0, enabling memory space and bus mastering, disabling link power management
  (ASPM).

## 9. Diagnostics without a serial port

- `serialInit` checks with the scratch register whether a UART is there. If it
  is not, serial output is skipped. The wait for the transmitter is bounded.
- **Kernel log** (`src/klog.go`): everything the kernel prints with
  `serialPrint*` also goes to memory. The first 24 KiB are kept for good, and
  later output goes to an 8 KiB ring, so that periodic messages cannot push out
  the boot log. System call 39 (`sys_klog`) reads it. `dmesg` is a shell
  built-in, because a new program would take one of the 32 file slots and, per
  run, one of the kernel-thread slots.
- **Hardware summary**: on a Multiboot 2 boot, a few lines are printed above
  the first prompt: screen mode, CPUs, tick source, USB controllers and
  keyboard, NIC with XID, MAC and link. They are the lines to photograph if
  something is missing.
- **Fatal exceptions**: on master an unexpected exception in kernel mode returns
  to the faulting instruction and repeats forever. A reporter for vectors
  without a handler now prints vector, error code and RIP on the screen and
  halts that CPU.
- **Panics**: the TinyGo runtime writes a panic message to the serial port only.
  `outb` in `src/stubs.S` now sends those bytes to the log and the screen too.
- **Interrupts left on by the firmware**: after a UEFI boot every IOAPIC entry
  and the local APIC's own interrupt sources are masked first.
- **PCI bridges**: memory access and bus mastering are switched on for bridges,
  which some firmware leaves off for devices it did not use.
