# Booting gooos from a USB stick on a real machine

gooos boots from a USB stick on a 64-bit PC with UEFI firmware and then runs
entirely in memory. It never writes to a disk of the machine. This page covers
making the stick, the first boot, and what to report if something does not work.

The target is the **GMKtec G10** (Ryzen 5 3500U). Everything here has been tried
in QEMU only. Parts marked *(not verified)* need confirmation on the machine.

What works after the boot: text console on HDMI or DisplayPort, USB keyboard,
wired Ethernet with a Realtek RTL8125. There is no Wi-Fi, no sound, no access to
disks, and files disappear when the machine is turned off.

## 1. Build

The build environment is described in the [README](../README.md#prerequisites).
Two more packages are needed for the stick, here for Ubuntu:

```bash
sudo apt install grub-efi-amd64-bin gdisk dosfstools mtools
make build
```

## 2. Make the stick

Choose one of the three ways. The first two also suit WSL2, which normally cannot
see USB disks as block devices.

### A. Copy files to a FAT32 stick (erases nothing)

A stick formatted as FAT32 only needs three files. On Linux, mount it and run:

```bash
scripts/make_usb.sh copy /media/you/STICK
```

On WSL2, make the stick visible first. In this example Windows shows it as `E:`.

```bash
sudo mkdir -p /mnt/e
sudo mount -t drvfs E: /mnt/e
scripts/make_usb.sh copy /mnt/e
sudo umount /mnt/e
```

Then eject the drive in Windows. Sticks larger than 32 GB usually come formatted
as exFAT, which UEFI firmware does not have to support. Use way B for those, or a
smaller stick.

The script refuses a stick that already has another `EFI/BOOT/BOOTX64.EFI`, such
as an installer.

### B. Write a disk image from Windows (erases the stick)

```bash
scripts/make_usb.sh image
```

This makes `tmp/gooos-usb.img` and needs no root. Copy it to a Windows folder,
for example with `cp tmp/gooos-usb.img /mnt/c/Users/you/Downloads/`, and write it
with [Rufus](https://rufus.ie) or [balenaEtcher](https://etcher.balena.io). Both
take an `.img` file as it is. **All data on the stick is lost**, so check the
selected drive twice.

### C. Write the stick from Linux (erases the stick)

Find the name of the stick with `lsblk`, unmount it, and run:

```bash
sudo scripts/make_usb.sh write /dev/sdX
```

The script shows model, size and contents of the disk and asks for its name
before it writes. It refuses partitions, disks that are neither removable nor
connected by USB, disks that are in use, and disks over 256 GiB. Afterwards it
reads the data back and compares.

### What is on the stick

| File | |
|---|---|
| `EFI/BOOT/BOOTX64.EFI` | GRUB, which the firmware starts |
| `boot/gooos/grub.cfg` | the menu, from `grub/usb.cfg` |
| `boot/gooos/kernel.bin` | the kernel with all programs inside |

After a rebuild with way A or B it is enough to replace `kernel.bin`.

## 3. Prepare the machine

1. Connect the display, a USB keyboard and a network cable. A keyboard with its
   own cable is the safest choice for the first try. Most wireless keyboards with
   a USB receiver should work too, Bluetooth does not.
2. Turn **Secure Boot** off in the firmware setup. GRUB on this stick is not
   signed.
3. Choose the stick in the firmware's boot menu. On GMKtec machines the keys are
   commonly `Esc` or `Del` for the setup and `F7` for the boot menu *(not
   verified for the G10)*. If the stick is listed twice, take the entry with
   `UEFI` in its name.

The internal disk, and the system on it, stay as they are. To go back, turn the
machine off and remove the stick. `exit` in the gooos shell stops the system but
does not turn the machine off: hold the power button.

## 4. First boot

1. The GRUB menu appears and starts the first entry after three seconds.
2. Lines of the kernel log scroll by for a few seconds.
3. The screen is cleared, and the shell shows what was found:

```
gooos shell v0.1
Type 'help' for available commands.

Screen:   1920x1080, scale 2
CPUs:     8 at 2096 MHz (PIT), tick from PIT
USB:      2 controllers, 1 keyboards
Network:  RTL8125D XID 688, xx:xx:xx:xx:xx:xx, no link yet
          run `dhcp` to get an address
`dmesg` shows the kernel log.

$
```

The numbers above are an example, not a record from the machine.

Then try, in this order:

| Step | Expected |
|---|---|
| type `ls` | a list of files |
| `edit hello.txt`, then `:q` | a text editor in colour |
| wait ten seconds after plugging in the cable, then `dhcp` | an address from your router |
| `ping` that address **from another computer** | replies |
| `wget http://...` to a small file on a computer in the same network, then `cat` the file | its contents |
| unplug the keyboard, plug it into another port, type | still works |

`wget` takes `http` only. gooos answers pings but has no `ping` program itself.

The keyboard layout is US English. Symbols on a Japanese keyboard are in other
places than printed.

## 5. If something does not work

The machine has no serial port, so **a photo of the screen is the report**.

- If there is a prompt: photograph the lines above it. If the keyboard works, run
  `dmesg` and photograph its pages. Any key shows the next page, `q` stops.
- If there is no prompt: photograph the last lines on the screen. The last one
  names the step that did not finish. A line starting with `FATAL` (red, at the
  top) or `panic:` is an error in the kernel, and the address in it tells where.
  It belongs to one particular build, so keep that `tmp/kernel.bin`.

Then try another entry of the boot menu:

| What happens | Entry to try |
|---|---|
| No menu | check Secure Boot and the boot menu choice; for way A check that the stick is FAT32 |
| Menu, then a black screen | connect the other display output and boot again |
| Stops after `SMP: starting the other CPUs` | one CPU only (`nosmp`) |
| Stops after `Interrupts: enabled` or at a line about the timer | timer tick from the local APIC (`tick=lapic`) |
| Stops after an `xHCI` or `USB` line | no USB driver (`nousb`) |
| Prompt, but the keyboard does nothing | another port; then no USB driver (`nousb`), where keys may still come through the firmware |
| Network shows `not usable` | send the photo, it names the chip |
| No link, or the connection is unstable | Ethernet up to 1 Gb/s (`net=1g`) |
| Stops after an `RTL8125` line | no network driver (`nonet`) |

Options can be combined: press `e` on a menu entry, add the words to the end of
the `multiboot2` line, and press `Ctrl-X`.

Useful in a report: the photo or photos, which menu entry was used, which ports
the keyboard and display were in, and what the machine was connected to.

## 6. Known limits

- Only memory below 1 GiB is used.
- On a machine with several CPUs, the shell stops starting programs after about
  24 of them (see the [README](../README.md#known-limitations)). Turn the machine
  off and on again.
- The RTL8125 driver was written without access to the chip and tested against a
  simple model. It loads none of Realtek's microcode patches.

## Background

How it works is described in
[impldoc/real_machine](../impldoc/real_machine/00_overview.md), and the state of
the work in [TODO-REAL-MACHINE.md](../TODO-REAL-MACHINE.md).
