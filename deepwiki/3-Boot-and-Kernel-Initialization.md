# Boot and Kernel Initialization

<details>
<summary>Relevant source files</summary>

- [`grub/grub.cfg`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/grub/grub.cfg)
- [`src/boot.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/boot.S)
- [`src/linker.ld`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/linker.ld)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/percpu.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/percpu.go)
- [`src/interrupt.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/interrupt.go)
- [`src/smp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/smp.go)
- [`src/preempt_phase.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_phase.go)
- [`src/elf.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/elf.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`scripts/tinygo_runtime.patch`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/tinygo_runtime.patch)
- [`user/cmd/sh/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/main.go)

</details>

This section covers everything between the GRUB menu entry and a shell prompt. Control enters at
`src/boot.S:_start`, in 32-bit protected mode, on the bootstrap processor (BSP). The assembly code builds
page tables, switches to 64-bit mode and calls the patched TinyGo runtime, which calls `src/main.go:main`.
That function brings up interrupts, timers, memory, the other processors (APs), the network card and the
kernel service threads, and stores the user programs in the in-memory filesystem.

Control leaves through `src/userspace.go:setupUserspace`, the last call in `main`. It loads `sh.elf` and
starts it on a kernel thread. `main` does not return: from then on its stack runs the dispatch loop for
CPU 0. The boot is complete only when the shell calls back with system call 38, which releases the APs and
allows timer preemption to begin.

## Components

- [3.1 Multiboot Entry and Long Mode Setup](3-Boot-and-Kernel-Initialization/3.1-Multiboot-Entry-and-Long-Mode-Setup.md):
  the Multiboot 1 header, the boot stack, the 1 GiB identity map, the switch to long mode, and the memory
  layout that `src/linker.ld` fixes.
- [3.2 Kernel Main Initialization Sequence](3-Boot-and-Kernel-Initialization/3.2-Kernel-Main-Initialization-Sequence.md):
  the ordered steps of `src/main.go:main`, what each one depends on, the hand-over to the shell, and the
  second stage in `src/main.go:bootActivatePostShellReady`.
- [3.3 Assembly Primitives](3-Boot-and-Kernel-Initialization/3.3-Assembly-Primitives.md):
  the functions in `src/stubs.S` that Go cannot express, such as port I/O, control registers, descriptor
  tables, the spinlock and the jump to Ring 3, plus the scheduler stubs that are linked but unused.
- [3.4 Boot Self-Tests and Stack Audit](3-Boot-and-Kernel-Initialization/3.4-Boot-Self-Tests-and-Stack-Audit.md):
  the checks that `main` runs on every boot, what they really prove, and the optional probes that
  compile-time flags keep off.

## Subsystem diagram

```mermaid
flowchart TD
    GRUB["grub/grub.cfg"] -->|"multiboot /boot/kernel.bin"| BOOT["src/boot.S: _start, long_mode_start"]
    LD["src/linker.ld"] -.->|"entry point, load address, heap and page-table placement"| BOOT
    BOOT -->|"call main"| RT["scripts/tinygo_runtime.patch: main, run"]
    RT -->|"heap and package init, then main.main"| MAIN["src/main.go: main"]
    STUBS["src/stubs.S"] -.->|"outb, lidt, sti, hlt, wrmsr"| MAIN
    MAIN -->|"idtInit, picRemap, pitInit"| INT["src/idt.go, src/pic.go, src/pit.go"]
    MAIN -->|"afterTicksInit, kschedSpawnAt"| KT["src/kthread_sched.go"]
    MAIN -->|"vmInit, captureBootPML4"| VM["src/vm.go"]
    LD -.->|"_alloc_start"| VM
    MAIN -->|"smpInit, INIT-SIPI-SIPI"| SMP["src/smp.go: apEntry on each AP"]
    MAIN -->|"pciInit, e1000Init, netInit"| NET["src/pci.go, src/e1000.go, src/net.go"]
    MAIN -->|"fsCreate, fsWrite"| FS["src/fs.go"]
    ELFS["src/user_binaries.go"] -->|"22 embedded ELF images"| MAIN
    MAIN -->|"setupUserspace"| ELF["src/elf.go: elfLoad"]
    FS -->|"sh.elf"| ELF
    ELF -->|"pumps kschedLoopOnce"| KT
    KT -->|"ring3WrapperKT, jumpToRing3"| SH["user/cmd/sh/main.go"]
    SH -->|"int 0x80, RAX = 38"| POST["src/main.go: bootActivatePostShellReady"]
    POST -->|"bspBootDone = 1"| SMP
    POST -->|"preemptPhaseSchedReady"| PH["src/preempt_phase.go"]
```

Solid arrows are calls or data handed over at run time. Dotted arrows are link-time placement and the
assembly functions that Go code calls.

## Data flow

1. **Load.** GRUB reads the single entry in `grub/grub.cfg` with no delay and loads `/boot/kernel.bin`. It
   finds the header built from `src/boot.S:MB_MAGIC` and jumps to `src/boot.S:_start`.
2. **32-bit code.** `_start` sets the 16 KiB boot stack and fills `pml4`, `pdp` and `pd` so that physical
   0 to 1 GiB is mapped onto itself with 2 MiB pages. It then enables PAE, long mode and paging, and
   far-jumps to `src/boot.S:long_mode_start`.
3. **64-bit code.** `long_mode_start` loads the segment registers, points the GS base at the zeroed block
   `src/boot.S:early_percpu_bsp` and calls `main`. This is the C symbol exported by the runtime file in
   `scripts/tinygo_runtime.patch`. Its `run()` initializes the heap and packages and calls the Go `main`.
4. **Interrupts.** `src/main.go:main` clears the screen, starts COM1, loads the IDT, moves the PIC to
   vectors 32 to 47, installs the real per-CPU block (`src/percpu.go:percpuInitBSPEarly`), and starts the
   timer and keyboard. Only then does it call `sti()`.
5. **Core services and checks.** `src/afterticks.go:afterTicksInit` prepares the kernel-thread scheduler and
   queues the first thread. `src/vm.go:vmInit` starts the page allocator. Between these steps `main`
   exercises the garbage collector, page mapping, the ELF parser and the filesystem, and it waits until
   200 timer ticks have passed.
6. **Processors and timers.** `src/smp.go:smpInit` wakes the APs, `src/gdt.go:gdtInit` installs the final
   GDT with Ring 3 segments and a TSS, and the LAPIC timer is calibrated against the PIT. The APs load
   their own tables and timer and then spin in `src/smp.go:apEntry`.
7. **Network, threads, files.** If a NIC is present, `src/e1000.go:e1000Init` and `src/net.go:netInit` run.
   `main` queues `src/fs.go:fsTask` and the network threads on CPU 0, then writes 22 ELF images and five
   text files into the filesystem.
8. **Shell.** `src/elf.go:elfLoad` reads `sh.elf` through `fsTask`, maps it, queues a kernel thread for it
   and enters the pump loop that dispatches threads on CPU 0.
9. **Second stage.** The shell prints its banner and calls `gooos.ShellReady()`.
   `src/userspace.go:sysShellReadyHandler` checks that the caller is the foreground process and calls
   `src/main.go:bootActivatePostShellReady`.

The last two steps are a request and an answer between three parties:

```mermaid
sequenceDiagram
    participant M as "main, boot stack, CPU 0"
    participant K as "ring3WrapperKT, kernel thread"
    participant S as "sh.elf, Ring 3"
    participant A as "apEntry, each AP"
    Note over A: waits while bspBootDone is 0
    M->>K: elfLoad queues the thread and pumps the scheduler
    K->>S: jumpToRing3
    S->>K: int 0x80 with RAX = 38
    K->>K: bootActivatePostShellReady
    K->>A: bspBootDone = 1
    K->>K: preemptPhaseAdvance(preemptPhaseSchedReady)
    A->>A: sti, markAPSchedulerEntered, apSchedulerEntry
    K-->>S: RAX = 0
```

## Shared data types

### `src/percpu.go:PerCPU`

This block connects the assembly and the Go side of the boot. `boot.S` reserves a zeroed stand-in for it,
the stubs read it through `%gs`, and `main` and `apEntry` install the real one for each CPU.

```go
type PerCPU struct {
	CPUIndex       uint32   // offset 0:  CPU index (0 = BSP)
	InterruptDepth uint32   // offset 4:  ISR nesting counter (%gs:4)
	SystemStack    uintptr  // offset 8:  scheduler stack for TinyGo
	TSSPtr         uintptr  // offset 16: pointer to this CPU's TSS
	APICID         uint32   // offset 24: LAPIC APIC ID
	WantReschedule uint32   // offset 28: timer preemption flag
	CurrentPML4    uintptr  // offset 32: CR3 of current goroutine
	CurrentPoolIdx int32    // offset 40: ring3 pool slot (-1 if kernel)
	SyscallDepth   uint32   // offset 44: syscall-dispatch depth (%gs:44)
	PreemptDisable uint32   // offset 48: spinlock-held / no-preempt nesting depth (%gs:48)
	_pad           [12]byte // pad to 64-byte cache line boundary
}
```

- `CPUIndex` is what `cpuID()` returns. In the early block it is 0, which is correct for the BSP.
- `InterruptDepth` is changed by every interrupt entry, so a valid GS base must exist before `sti()`.
- `PreemptDisable` is changed by the spinlock stubs, which already run before the real block is installed.
- `APICID` stays 0 until `src/percpu.go:percpuInitBSPLate`, because reading it needs the LAPIC page that
  `smpInit` maps.
- The offsets are written as literal numbers in assembly, so the field order must not change.

Later uses of the fields are described in [5 Multiprocessor Support](5-Multiprocessor-Support.md).

### `src/interrupt.go:InterruptHandler`

```go
// InterruptHandler is a function that handles a specific interrupt vector.
type InterruptHandler func(vector uint64)

// handlers is the table of registered interrupt handlers, indexed by vector.
var handlers [256]InterruptHandler
```

`main` connects devices to the kernel by filling this table with `src/interrupt.go:registerHandler`. A later
registration replaces an earlier one: `main` first gives vectors 32 to 47 a default handler that only
acknowledges the interrupt, and then overrides the timer, keyboard and NIC vectors. Vector `0x80` is not in
the table, because `go_interrupt_handler` sends it to `syscallDispatch` directly.

### Boot handshake words

There is no struct for the boot state that the processors share. It consists of plain variables, for example:

```go
var gdtReady uint32
```

```go
var bspBootDone uint32
```

| Variable | Set by | Effect |
|---|---|---|
| `src/smp.go:gdtReady` | `main`, after `gdtInit` | APs may copy the GDT template |
| `src/lapic_timer.go:lapicCalibratedInitCnt` | `lapicTimerCalibrate` | APs may start their own LAPIC timer |
| `src/smp.go:bspBootDone` | `bootActivatePostShellReady` | APs enable interrupts and enter their dispatcher |
| `src/preempt_phase.go:preemptPhase` | `preemptPhaseAdvance`, `markAPSchedulerEntered` | the BSP timer may broadcast preemption |

## Key design decisions

- **Boot has two stages.** The APs are awake early, but they wait with interrupts off until the shell runs.
  If the shell cannot start, they never leave that loop.
- **Kernel code uses physical addresses directly.** The kernel is linked at its load address of 1 MiB, and
  the boot map covers only the first 1 GiB. An address above that, such as the LAPIC page, needs
  `src/vm.go:mapPage` first. The boot page tables stay in use for the life of the system.
- **`main` is not a kernel thread.** It keeps the boot stack and becomes the pump in
  `src/elf.go:elfLoad`. A thread queued during boot therefore runs only after `setupUserspace` is reached.
- **There are no goroutines in the kernel.** `src/target.json` sets `"scheduler": "none"`. The boot message
  "Scheduler: TinyGo goroutines active" and several comments in `src/main.go` describe an older design.
- **The legacy PIC delivers device interrupts.** The call to `ioapicInit()` is commented out in `main`. See
  [4 Interrupts, Timers and CPU Protection](4-Interrupts-Timers-and-CPU-Protection.md).
- **Tests are part of the boot.** The self-tests run in the production kernel and report on COM1. Almost
  all of them let the boot continue after a failure, so a harness has to read the log.

Two findings, both read from the code and not run, matter before relying on this section:

- The Multiboot memory information is discarded and the page allocator has no upper limit, so nothing
  detects running past installed RAM
  ([3.1](3-Boot-and-Kernel-Initialization/3.1-Multiboot-Entry-and-Long-Mode-Setup.md#edge-cases-and-invariants)).
- `src/stubs.S:spinlockAcquire` does not mark the lock as held after a contended wait, so mutual exclusion
  can fail when two CPUs compete for a lock
  ([3.3](3-Boot-and-Kernel-Initialization/3.3-Assembly-Primitives.md#spinlock)).

What the boot leads into is covered in [6 Kernel Threads](6-Kernel-Threads.md),
[7 Memory Management](7-Memory-Management.md) and
[8 Processes and System Calls](8-Processes-and-System-Calls.md). How the kernel image is built is covered in
[2 Build System and Toolchain](2-Build-System-and-Toolchain.md).

Sources:

- `grub/grub.cfg`
- `src/boot.S`
- `src/linker.ld`
- `src/main.go`
- `src/percpu.go`
- `src/interrupt.go`
- `src/smp.go`
- `src/preempt_phase.go`
- `src/elf.go`
- `src/userspace.go`
- `scripts/tinygo_runtime.patch`
- `user/cmd/sh/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
