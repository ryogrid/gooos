# Networking

<details>
<summary>Relevant source files</summary>

- [`src/e1000.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/e1000.go)
- [`src/ethernet.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/ethernet.go)
- [`src/ipv4.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/ipv4.go)
- [`src/net.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/net.go)
- [`src/netsock.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/netsock.go)
- [`src/tcp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/tcp.go)
- [`src/udp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/udp.go)
- [`src/arp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/arp.go)
- [`src/icmp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/icmp.go)
- [`src/tcp_retx.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/tcp_retx.go)
- [`src/kthread_queue.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_queue.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)

</details>

gooos has its own IPv4 network stack, written in Go inside the kernel. It drives one kind of network card, the Intel 82540EM that QEMU emulates as `e1000`, and implements Ethernet II, ARP, IPv4, ICMP echo, UDP and TCP on top of it. The files under `src` are layered by function calls, not by packages: each layer parses its header, picks the next handler with a `switch`, and calls it. User programs use the stack through twelve system calls.

Data enters from two sides. Frames from the wire are polled out of the card's receive ring by one kernel thread, `src/net.go:netRxLoop`, which also runs the whole protocol input path. Data from programs enters through the handlers in `src/netsock.go`, on the CPU that runs the calling process. Both sides leave through the same function, `src/e1000.go:e1000Transmit`. The control path starts in `src/main.go:main`: if the PCI scan finds the card, it initialises the driver, calls `src/net.go:netInit` to set a fixed address (10.0.2.15/24, gateway 10.0.2.2), and starts the network threads. Without a card none of this runs and the kernel boots normally. `Makefile:run-net` starts QEMU with a matching card and address range.

## Components

- [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md): finds the card, maps its registers, sets up the DMA rings (64 receive, 32 transmit descriptors), and sends and receives whole frames.
- [10.2 Network Services and RX Dispatch](10-Networking/10.2-Network-Services-and-RX-Dispatch.md): the IP configuration, the kernel threads, the receive loop, the EtherType switch and the diagnostic dump.
- [10.3 Packet Buffers, Helpers and Statistics](10-Networking/10.3-Packet-Buffers-Helpers-and-Statistics.md): the counters in `netStats`, address formatting, and a packet buffer pool that is tested at boot but carries no packets.
- [10.4 Ethernet and ARP](10-Networking/10.4-Ethernet-and-ARP.md): frame parsing and building, the 16-entry ARP cache, and the blocking lookup of a next hop.
- [10.5 IPv4 and ICMP](10-Networking/10.5-IPv4-and-ICMP.md): header validation, the destination filter, the common send function `ipv4Send`, and the answer to ping.
- [10.6 UDP](10-Networking/10.6-UDP.md): the table that maps ports to queues, unicast and broadcast sending, and the echo service on port 7.
- [10.7 TCP](10-Networking/10.7-TCP.md): connections, segments, timers, flow control and congestion control, and the echo service on port 8080.
- [10.8 Socket System Calls](10-Networking/10.8-Socket-System-Calls.md): system calls 22 to 33, which turn UDP ports and TCP connections into file descriptors.

## Subsystem diagram

Solid arrows carry packet data, dashed arrows are control. Every box is a source file.

```mermaid
flowchart TD
    SDK["user/gooos/net.go"]
    SYSC["src/userspace.go"]
    SOCK["src/netsock.go"]
    Q["src/kthread_queue.go: udpDgramQueue"]
    UDP["src/udp.go"]
    TCP["src/tcp.go, tcp_segment.go, tcp_flow.go, tcp_cc.go, tcp_rtt.go"]
    RETX["src/tcp_retx.go"]
    ICMP["src/icmp.go"]
    IP["src/ipv4.go"]
    ARP["src/arp.go"]
    ETH["src/ethernet.go"]
    NET["src/net.go"]
    E["src/e1000.go"]
    IRQ["src/e1000_irq.go"]
    PCI["src/pci.go"]
    MAIN["src/main.go"]

    MAIN -. "first: pciInit" .-> PCI
    MAIN -. "second: e1000Init" .-> E
    MAIN -. "then: netInit, netSpawnServices" .-> NET
    IRQ -. "counts, reads ICR, no wake-up" .-> E
    E -->|"e1000TryReceive"| NET
    NET -. "ethernetParse, isForUs" .-> ETH
    NET -->|"0x0806"| ARP
    NET -->|"0x0800"| IP
    IP <-->|"protocol 1, echo reply"| ICMP
    IP <-->|"protocol 17, udpSend"| UDP
    IP <-->|"protocol 6, tcpSendSegment"| TCP
    IP -. "arpResolve" .-> ARP
    RETX -->|"resend SYN and FIN, timer scan"| TCP
    UDP -->|"TryPush"| Q
    Q -->|"Pop, TryPop"| SOCK
    SDK -->|"int 0x80"| SYSC
    SYSC --> SOCK
    SOCK -->|"sendto, sendto_bcast"| UDP
    SOCK <-->|"txBuf, rxBuf, accept queue"| TCP
    IP -->|"frame"| E
    ARP -->|"frame"| E
    UDP -->|"udpSendRaw, no ARP"| E
```

`src/netstats.go` is left out because nearly every box updates it.

## Data flow

### From the wire to a program

1. The card writes a frame into a receive buffer and marks its descriptor as done. It may also raise an interrupt, but `src/e1000_irq.go:handleE1000IRQ` only counts it, reports link changes and acknowledges it. It wakes nobody.
2. `src/net.go:netRxLoop` runs `src/net.go:drainRxRing` on every pass. `src/e1000.go:e1000TryReceive` copies the frame into a new slice and returns the descriptor to the card.
3. `src/net.go:ethernetDispatch` drops frames outside 60 to 1518 bytes and frames for other MAC addresses, then calls `src/arp.go:arpHandle` or `src/ipv4.go:ipv4Handle`.
4. `ipv4Handle` validates the header, accepts only the kernel's own address and broadcasts, and switches on the protocol number.
5. The last step differs by protocol:
   - **ICMP:** `src/icmp.go:icmpHandle` builds the echo reply and sends it at once.
   - **UDP:** `src/udp.go:udpHandle` checks the checksum, looks up the port and pushes a copy of the payload onto the bound queue. `TryPush` wakes the thread waiting there.
   - **TCP:** `src/tcp.go:tcpHandle` finds the connection, stores in-order payload in `rxBuf` and sends an ACK. The reading process is not woken. It looks again every 5 ticks (50 ms).

Steps 2 to 5 are nested calls on one thread. Only at the end, for UDP and TCP, does data pass to another thread.

### From a program to the wire

1. `src/userspace.go:syscallDispatch` calls a handler in `src/netsock.go`, which checks the user pointer range and copies the bytes into the kernel.
2. For UDP, `src/udp.go:udpSend` adds header and checksum. For TCP, `src/netsock.go:sysTcpSendHandler` writes into `txBuf`, and `src/netsock.go:tcpTCBDrainTX` sends as much as both windows allow through `src/tcp.go:tcpSendSegment`.
3. `src/ipv4.go:ipv4Send` asks `src/net.go:nextHopIP` for the destination itself or the gateway, and `src/arp.go:arpResolve` for its MAC address. On a cache miss the calling thread waits up to 2 seconds.
4. `ipv4Send` builds the frame in one slice, and `src/e1000.go:e1000Transmit` copies it into the transmit ring. It returns `false` if the next slot is still in flight. No layer queues the packet for later.

DHCP messages skip step 3: `src/udp.go:udpSendRaw` writes the broadcast MAC address and source 0.0.0.0 itself.

The sequence shows both directions for a program that echoes UDP datagrams, such as `user/cmd/udpecho/main.go`. The three threads are the point: the program and the receive loop meet only at the queue.

```mermaid
sequenceDiagram
    participant P as "process (syscall on its CPU)"
    participant Q as "udpDgramQueue"
    participant RX as "netRxLoop (CPU 0)"
    participant NIC as "e1000 rings"
    P->>Q: sysRecvfromHandler, Pop parks the thread
    RX->>NIC: e1000TryReceive
    NIC-->>RX: frame
    RX->>RX: ethernetDispatch, ipv4Handle, udpHandle
    RX->>Q: TryPush(UDPDatagram), kschedWake
    Q-->>P: datagram, copied to user memory
    P->>P: sysSendtoHandler, udpSend, ipv4Send
    P->>P: arpResolve(next hop), waits only on a miss
    P->>NIC: e1000Transmit(frame)
```

## Shared data types

Between the driver, the dispatcher and the IP layer a packet is just a `[]byte`. Each parser returns a small header struct in host byte order plus the remaining slice. The structs are decoded copies and are never laid over packet memory.

`src/ethernet.go:EthernetHeader`

```go
type EthernetHeader struct {
	Dst       [6]byte
	Src       [6]byte
	EtherType uint16 // host byte order
}
```

`src/ipv4.go:IPv4Header` is what `ipv4Handle` passes to the three protocol handlers:

```go
type IPv4Header struct {
	VersionIHL  uint8
	TOS         uint8
	TotalLength uint16
	ID          uint16
	FlagsOffset uint16 // combined: flags in top 3 bits, offset in low 13
	TTL         uint8
	Protocol    uint8
	Checksum    uint16
	SrcIP       uint32
	DstIP       uint32
	HeaderLen   int // IHL * 4
}
```

`Protocol` selects the handler. `SrcIP` and `DstIP` go into the UDP and TCP checksums, and `SrcIP` is the address a reply goes to. Everywhere in the stack an IPv4 address is a `uint32` with the first octet in the top byte, so 10.0.2.15 is `0x0A00020F`.

`src/udp.go:UDPDatagram` crosses from the receive thread to a listener:

```go
type UDPDatagram struct {
	SrcIP   uint32
	SrcPort uint16
	DstPort uint16
	Data    []byte
}
```

`Data` is a private copy that belongs to the receiver. Datagrams wait in a `src/kthread_queue.go:udpDgramQueue`, a ring of 16. The bind table entry (`src/udp.go:UDPBinding`) and the socket that owns the port hold the same queue pointer.

`src/tcp.go:TCB` is one TCP connection. This excerpt keeps the fields that other files need to identify it and move data. The rest is explained under [10.7.1 TCP Connections and State Machine](10-Networking/10.7-TCP/10.7.1-TCP-Connections-and-State-Machine.md):

```go
type TCB struct {
	// 4-tuple identity (host byte order).
	localIP    uint32
	localPort  uint16
	remoteIP   uint32
	remotePort uint16

	// State.
	state tcbState
	// ...
	txBuf tcpRingBuf
	rxBuf tcpRingBuf
	// ...
	active    bool // false = slot is free
}
```

TCBs live in the fixed array `tcbTable`. A slot is in use while `active` is true. The receive thread, the timer thread and system calls all work on the same slot, and `tcbTableLock` protects it.

`src/netsock.go:socketFd` connects this to a process's descriptor table:

```go
type socketFd struct {
	kind uint8 // discriminant; see sockKind* constants

	// UDP fields (valid when kind == sockKindUDP).
	localPort uint16
	bound     bool
	recvQ     *udpDgramQueue

	// TCP fields (valid when kind ∈ {sockKindTCPIdle,
	// sockKindTCPListener, sockKindTCPConn}).
	tcpListener *tcpListener
	tcpTCB      *TCB
}
```

`kind` says whether the socket is UDP, an unused TCP socket, a listener or a connection. The TCP pointers refer to table slots and own nothing.

## Key design decisions

- **Reception is polled.** `netRxLoop` never sleeps. It yields after each empty check and stays runnable on CPU 0. The comments that describe it as a goroutine or announce a wait on `rxSignalCh` are out of date: the kernel is built with `scheduler: none`, and no such variable exists.
- **All network service threads run on CPU 0.** These are `netRxLoop`, `udpEcho`, `tcpEcho`, `tcpRTOScanner` and `netDiagLoop`. System calls do not: `src/kthread_ring3.go:kschedSpawnRing3Wrapper` places programs on the other CPUs when there are any. Shared tables therefore need their spinlocks.
- **One timer thread serves every TCP connection.** `src/tcp_retx.go:tcpRTOScannerLoop` scans the table every 5 ticks. There are no timers per connection.
- **Sending can block, so no lock may be held across it.** `ipv4Send` may park in `arpResolve`. TCP code updates a TCB under the lock, releases the lock, and then sends.
- **Everything has a fixed size.** There are 16 ARP entries (`src/arp.go:arpCacheSize`), 8 bound UDP ports (`src/udp.go:udpMaxBinds`), 16 TCP connections (`src/tcp.go:tcbMax`), 4 TCP listeners (`src/tcp.go:tcpMaxListeners`) and 8192 bytes of buffer per TCP direction (`src/tcp.go:tcpTxBufSize`, `src/tcp.go:tcpRxBufSize`). The kernel's echo services use one UDP port and one listener of these.
- **Not implemented.** IPv4 fragments are dropped on input and never produced. There is no routing table beyond "own subnet or gateway", no loopback, no multicast, no IPv6 and no DNS resolver in the kernel. TCP discards out-of-order segments.
- **Addresses are global and unprotected.** `netInit` sets them, and any process can replace them with `src/netsock.go:sysNetConfigHandler`. The DHCP client in `user/cmd/dhcp/main.go` works this way.

### Before you rely on it

These three points come from reading the code, not from running it:

- Programs cannot send larger amounts over TCP reliably: acknowledged bytes are never removed from `txBuf`, so a connection accepts 8192 bytes in total and a write after an ACK sends old bytes again, and lost data segments are not repeated. See [10.7.4 TCP Flow Control](10-Networking/10.7-TCP/10.7.4-TCP-Flow-Control.md) and [10.7.3 TCP Retransmission and RTT Estimation](10-Networking/10.7-TCP/10.7.3-TCP-Retransmission-and-RTT-Estimation.md).
- When `netRxLoop` itself sends a reply and the next hop is not in the ARP cache, it waits for a frame only it could read, so all reception stops for 2 seconds. See [10.2 Network Services and RX Dispatch](10-Networking/10.2-Network-Services-and-RX-Dispatch.md).
- `e1000Transmit` has no lock although threads on CPU 0 and processes on other CPUs call it, so two overlapping sends can overwrite each other's frame. See [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md).

Related sections: [6 Kernel Threads](6-Kernel-Threads.md) for parking and wake-up, [8 Processes and System Calls](8-Processes-and-System-Calls.md) for the trap path, [11 Userspace Runtime and SDK](11-Userspace-Runtime-and-SDK.md) for the Go wrappers, [12 User Programs](12-User-Programs.md) for the network programs, and [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md) for the network tests.

Sources:

- `src/e1000.go`
- `src/ethernet.go`
- `src/ipv4.go`
- `src/net.go`
- `src/netsock.go`
- `src/tcp.go`
- `src/udp.go`
- `src/arp.go`
- `src/icmp.go`
- `src/tcp_retx.go`
- `src/kthread_queue.go`
- `src/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
