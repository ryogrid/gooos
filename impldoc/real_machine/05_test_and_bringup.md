# Testing and first boot

## 1. What each environment can show

| Item | QEMU | G10 only |
|---|---|---|
| Multiboot 2 entry, tags, options | yes, with OVMF | the firmware's own memory map |
| Allocator staying inside usable memory | yes, plus a synthetic map | |
| Framebuffer console, editor | yes (screenshots) | resolution, speed, write-combining |
| Tick fallback | yes, forced with `tick=lapic` | whether the PIT path works |
| Other CPUs, cache bits in the trampoline | start-up only | speed, eight threads |
| xHCI, keyboard, hub, hot plug | yes (`qemu-xhci`, `usb-kbd`, `usb-hub`) | AMD controllers, firmware handoff, hubs with transaction translators |
| RTL8125 rings, ARP/DHCP/TCP over them | against a home-made device model | everything about the real chip |
| USB image | boots in OVMF as a USB disk | boots from the G10's firmware |

## 2. Automated tests

- The existing `scripts/test_*.sh`, before and after, for the BIOS + e1000 + PS/2
  configuration.
- `scripts/test_uefi_boot.sh`: boots the USB image under OVMF, checks the tags,
  the console (by screenshot), typing through a USB keyboard directly and behind
  a hub, unplugging and replugging it, and the `tick=lapic` and `nosmp` options.
- `scripts/test_rtl8125.sh`: DHCP, a 10,000-byte download and 600 UDP echoes for
  each variant of the chip, and recovery from a transmitter that stops. It needs
  a QEMU with the device model in `scripts/qemu_rtl8125/`, which `build.sh` there
  builds, so it is not part of the normal test run.
- `scripts/test_memmap.sh`: host test of the memory map code with made-up maps,
  among them overlapping and unaligned ranges. It needs Go only.

## 3. First boot on the G10

The user-facing procedure is in `docs/real_machine_usb_boot.md`. In outline:

1. Make the stick, disable Secure Boot, choose the stick in the boot menu.
2. The screen tells how far the boot got. Each step prints one line before the
   next one starts.
3. At the prompt, read the hardware summary and type `help`.
4. `dhcp`, then `ping` the address from another computer, then `wget`.

If something fails, a photograph of the screen is the report: the hardware
summary if there is a prompt, otherwise the last lines. With a working keyboard,
`dmesg` shows more.

| What is seen | Likely area | Try |
|---|---|---|
| GRUB menu does not appear | stick, Secure Boot, boot order | |
| Menu appears, then a black screen | framebuffer or entry code | photograph of the menu's `e` view |
| Stops at the SMP line | other CPUs | `nosmp` entry |
| Stops at the timer line | tick | `tick=lapic` entry |
| Prompt, but no keys | USB | other port, `nousb` entry |
| Prompt and keys, no link | RTL8125 | `net=1g` entry |
