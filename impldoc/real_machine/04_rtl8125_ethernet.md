# Ethernet: NIC abstraction and RTL8125 driver

## 1. NIC abstraction (`src/nic.go`)

ARP, IPv4, UDP and the socket layer call `e1000Transmit`, `e1000MAC` and
`e1000Found` directly. They go through one table now, as sketched in
`impldoc/rtl8111h_overview.md` on the branch `rtl8111h-driver`:

```go
type nicDriver struct {
    name     string
    mac      [6]byte
    transmit func([]byte) bool
    receive  func() []byte      // one frame, or nil
    linkUp   func() bool
}
var activeNIC *nicDriver        // nil: no usable NIC
```

- `nicTransmit` takes a new leaf lock. User programs send from several CPUs, and
  the ring index of the e1000 driver was not protected.
- If an e1000 is present it is used; otherwise an RTL8125. This keeps QEMU as it
  is.
- The static address `10.0.2.15` belongs to QEMU's user network. With an RTL8125
  the interface starts without an address, and the existing `dhcp` program
  configures it.

## 2. Which chips

The chip is identified by `TxConfig & 0x7CF00000`:

| Value | Chip | Receive descriptor |
|---|---|---|
| `0x60900000` | RTL8125A | 32 bytes |
| `0x64100000` | RTL8125B / BG | 32 bytes |
| `0x68100000` | RTL8125BP | 16 bytes |
| `0x68800000`, `0x68900000` | RTL8125D | 16 bytes |

An unknown value is printed on the screen and the chip is left alone.

## 3. Source of the register sequences

Realtek does not publish a programming manual for these chips. The driver is a
port of OpenBSD's `sys/dev/pci/if_rge.c` (ISC licence), revision 1.53 of
2026-12-16, reduced to one receive queue, one transmit queue, no offloads and no
interrupts. Each function in `src/rtl8125.go` names the OpenBSD function it
follows, so the two can be compared side by side.

**Left out on purpose: microcode.** OpenBSD loads MAC and PHY patches from
firmware files. Linux treats the PHY patch as optional and has no MAC patch.
Link and traffic on an RTL8125D without the PHY patch have been reported, at
2.5 Gb/s too [1]. gooos runs the chip with the code in its ROM, or with whatever
the firmware loaded earlier. The patch level is logged. Consequences:

- The long PHY tuning tables of the 8125A and 8125D belong to the patched PHY
  code and are left out. The short tables of the 8125B and 8125BP are applied.
- If 2.5 Gb/s turns out to be unstable, `net=1g` limits the advertisement.

[1] netdev, "RTL8125D breaks at 2.5Gbps", 2026-08.

## 4. Bring-up

1. PCI: power state D0, memory space and bus master on, ASPM off, BAR2 mapped
   uncached.
2. Read the XID and the MAC address (`0x19E0`).
3. Leave out-of-band mode: reset, clear the OOB flag, wait for the shared FIFO.
   Firmware or another operating system may have left the chip in wake-on-LAN
   state.
4. Power up the PHY, disable UPS and the MAC patch break points, reset.
5. PHY: reset, per-chip table, switch off EEE and the link-down power saving.
6. Program rings, receive and transmit configuration, and the MAC OCP registers.
7. Advertise 10/100/1000/2500, restart auto-negotiation, enable receive and
   transmit.

Steps 3-7 take well under a second, apart from the PHY waits, which are
bounded. Negotiating 2.5 Gb/s takes several seconds. Boot does not wait for it;
the change is reported when it happens.

## 5. Data path

- 256 receive and 64 transmit descriptors, one 2 KiB buffer each, from
  `allocPagesContig`.
- **Transmit**: copy the frame, pad to 60 bytes, write the descriptor, set the
  OWN bit last, ring the doorbell (`0x90`). If the next descriptor is still
  owned by the chip, the frame is dropped and the call returns false, like the
  e1000 driver.
- **Receive**: if the next descriptor is no longer owned by the chip, check the
  error and fragment bits, copy the frame without its CRC, and give the buffer
  back.
- x86 keeps stores in order, so the OWN bit needs only a compiler barrier, which
  the non-inlined accessor functions provide.

## 6. Watching the chip

`netDiag` prints the active NIC, link state and speed. Once a second the receive
thread compares the link state with the last one and logs changes. If a
transmit descriptor stays owned by the chip for 5 s while the link is up, the
chip is initialised again once per occurrence.

## 7. What cannot be tested here

QEMU has no RTL8125. The ring handling and the stack above it are exercised
against a small device model written for this purpose (see
[05](05_test_and_bringup.md)). That model is built from the same understanding
as the driver, so it can show programming mistakes, but not wrong assumptions
about the chip. PHY bring-up and the link can only be verified on the G10.
