# USB keyboard

## 1. Scope

- Host controller: xHCI. On the Ryzen 5 3500U both on-chip USB controllers are
  xHCI, and there is no EHCI or UHCI companion.
- Several controllers, root ports, and external or internal hubs (up to five
  levels). The rear USB 2.0 port may be wired through an internal hub.
- Devices: keyboards that implement the HID *boot protocol*, which is every
  ordinary USB keyboard and most wireless receivers. Keyboards can be plugged
  and unplugged at any time.
- Not covered: SuperSpeed devices (no keyboard is one), isochronous transfers,
  mice, storage, LEDs.

Firmware keeps a USB keyboard working through emulated PS/2 ports until an
operating system takes over the controller. With `nousb` gooos leaves the
controller alone and may still get keys through the existing PS/2 path.

## 2. Files

| File | Contents |
|---|---|
| `src/xhci.go` | controller setup, rings, commands, control and interrupt transfers |
| `src/usb.go` | ports, enumeration, hubs, the `usbTask` kernel thread |
| `src/usb_kbd.go` | HID report to scancode translation, key repeat |

## 3. Controller setup

Following the xHCI 1.2 specification, section 4.2:

1. PCI: class `0C.03.30`, power state D0, memory space and bus master on, BAR0
   (64-bit) mapped uncached.
2. Firmware handoff (extended capability 1): set *OS owned*, wait up to 1 s for
   *BIOS owned* to clear, then disable the SMI sources. If the firmware does not
   answer, take the controller anyway.
3. Halt, reset, wait for *controller not ready* to clear.
4. Allocate the device context array, scratchpad buffers, command ring, one
   event ring segment.
5. Leave interrupts disabled, set *run*.
6. Power the ports and wait 100 ms for connections to settle.

All rings are one 4 KiB page (256 TRBs) and come from `allocPagesContig`, so
physical and virtual addresses are equal. Context size (32 or 64 bytes) follows
`HCCPARAMS1.CSZ`. The PCD attribute is not needed for these pages because PCI
DMA is cache coherent on x86. TRBs are written with the cycle bit last.

## 4. Transfers

One event ring per controller carries command completions, transfer events and
port changes. `xhciPoll` drains it and files each event under its slot and
endpoint. Callers that need an answer poll until their completion arrives or a
TSC deadline passes:

- Commands: 1 s. Control transfers: 1 s.
- Keyboard reports that arrive in the meantime are processed in passing, so
  enumerating one device does not stall another.

Errors: a STALL on endpoint 0 is normal, as some keyboards refuse `SET_IDLE`. It is
cleared with *Reset Endpoint* and *Set TR Dequeue Pointer*. The same recovery
runs for the interrupt endpoint after a transaction error, and after repeated
failures the device is dropped until it is plugged in again.

## 5. Enumeration

For a connected port with a low-, full- or high-speed device:

1. Reset the port, wait for the reset change, then 20 ms of recovery.
2. *Enable Slot*, *Address Device* with the maximum packet size implied by the
   speed (8 or 64).
3. Read 8 bytes of the device descriptor. If a full-speed device reports a
   different packet size for endpoint 0, *Evaluate Context*.
4. Read the whole device and configuration descriptors.
5. Hub class: `SET_CONFIGURATION`, read the hub descriptor, update the slot
   context (hub bit, port count, think time), power the ports. Then treat each
   port like a root port, through class requests. Low- and full-speed devices
   behind a high-speed hub need the hub's slot and port in their slot context
   (transaction translator).
6. Otherwise look for an interface with class 3, subclass 1, protocol 1 in any
   position: *Configure Endpoint* for its interrupt IN endpoint,
   `SET_CONFIGURATION`, `SET_PROTOCOL(boot)`, `SET_IDLE(0)`, queue the first
   report buffer.

The first scan runs before the shell starts and is bounded to a few seconds, so
that the hardware summary can show the result. After that `usbTask` on CPU 0
polls the event rings every tick (10 ms) and the port status every 100 ms.

## 6. Keys

The eight-byte boot report lists the modifier bits and up to six pressed keys.
Each report is compared with the previous one, and every change becomes a
PS/2 set 1 make or break code for the existing `processKeyboardScancode`. So
shift, control, arrow keys and the editor work as with a PS/2 keyboard, and
nothing above `gooosKbdRing` changes.

- The translation runs with interrupts disabled, since the PS/2 handler shares
  the modifier state.
- USB keyboards do not repeat keys by themselves. The newest pressed key
  repeats after 500 ms, every 30 ms.
- A report full of `0x01` (too many keys) is ignored.
- When a keyboard is unplugged, all its keys are released.
- Right control is sent without the `E0` prefix, because
  `processKeyboardScancode` would carry the prefix over to the next key.
