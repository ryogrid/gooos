# Interrupts, Timers and CPU Protection

<details>
<summary>Relevant source files</summary>

- [`src/gdt.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/gdt.go)
- [`src/idt.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/idt.go)
- [`src/isr.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/isr.S)
- [`src/interrupt.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/interrupt.go)
- [`src/goroutine_irq.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/goroutine_irq.go)
- [`src/pic.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/pic.go)
- [`src/pit.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/pit.go)
- [`src/lapic_timer.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/lapic_timer.go)
- [`src/afterticks.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/afterticks.go)
- [`src/percpu.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/percpu.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`src/kthread_ring3.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_ring3.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)

</details>

This section covers the ways control enters the gooos kernel after boot, and the CPU tables that make those entries safe. Exceptions, device interrupts, inter-processor interrupts (IPIs), timer ticks and `int 0x80` system calls all take the same route: a gate in `src/idt.go:idtTable`, a stub in `src/isr.S`, and then the Go function `src/interrupt.go:go_interrupt_handler`. When the interrupted code was a user program, the CPU also switches to the kernel stack named in the Task State Segment (TSS) that `src/gdt.go` maintains. Control leaves again through `iretq` at the end of `src/isr.S:isr_common`, either at once or after other threads have run in between.

Two clocks use this path. The Programmable Interval Timer (PIT) interrupts only the bootstrap processor (BSP) and counts time in `src/pit.go:pitTicks`, on which sleeps and timeouts are based. The Local APIC (LAPIC) timer interrupts every CPU, and on the BSP it decides when running threads are preempted. The section borders on [Multiprocessor Support](5-Multiprocessor-Support.md) (IPIs and per-CPU blocks), [Kernel Threads](6-Kernel-Threads.md) (what runs after a preemption or a wake-up) and [Processes and System Calls](8-Processes-and-System-Calls.md) (what vector `0x80` calls).

## Components

- [4.1 GDT and Task State Segments](4-Interrupts-Timers-and-CPU-Protection/4.1-GDT-and-Task-State-Segments.md): the segment table with Ring 0 and Ring 3 descriptors, one copy and one TSS per CPU, and `src/gdt.go:tssSetRSP0`, which selects the kernel stack for the next entry from Ring 3.
- [4.2 IDT, ISR Stubs and Dispatch](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md): the 256 gates and stubs, the common save and restore code, the handler table, the per-CPU depth counters, and the preempt IPI handler.
- [4.3 PIC and PIT](4-Interrupts-Timers-and-CPU-Protection/4.3-PIC-and-PIT.md): the legacy 8259A interrupt controller, which is the one in use, and the 100 Hz tick that advances `pitTicks`.
- [4.4 LAPIC Timer and IOAPIC](4-Interrupts-Timers-and-CPU-Protection/4.4-LAPIC-Timer-and-IOAPIC.md): the per-CPU timer, its calibration against the PIT, the conditions under which it starts preempting, and the IOAPIC code that is present but not called.
- [4.5 Timed Waits with afterTicks](4-Interrupts-Timers-and-CPU-Protection/4.5-Timed-Waits-with-afterTicks.md): the table of 256 deadlines and the `timerDispatcher` thread that wakes sleeping threads.
- [4.6 Fault Handling and Panic Output](4-Interrupts-Timers-and-CPU-Protection/4.6-Fault-Handling-and-Panic-Output.md): what happens on a page fault, a division error or any other exception, and how the kernel prints without allocating.

## Subsystem diagram

```mermaid
flowchart TD
    USER["Ring 3 program"]
    PIT["src/pit.go: PIT channel 0"]
    KBD["src/keyboard.go, src/e1000_irq.go: devices"]
    PIC["src/pic.go: 8259A, vectors 32-47, BSP only"]
    LT["src/lapic_timer.go: LAPIC timer, vector 0xFE, every CPU"]
    IPI["src/ipi.go: IPIs, vectors 0xFB and 0xFC"]
    GDT["src/gdt.go: TSS.RSP0 of this CPU"]
    ISR["src/idt.go gate, src/isr.S isr_common"]
    DISP["src/interrupt.go: go_interrupt_handler"]
    SYS["src/userspace.go: syscallDispatch"]
    PF["src/vm.go: handlePageFault"]
    HT["src/pit.go: handleTimer, pitTicks++"]
    HL["src/lapic_timer.go: handleLAPICTimer"]
    HP["src/goroutine_irq.go: handlePreemptIPI"]
    AT["src/afterticks.go: timerDispatcher"]
    SCHED["src/kthread_sched.go: ready queues, kschedYield"]
    RES["src/kthread_ring3.go: kthreadResumeRing3Ctx"]

    PIT --> PIC
    KBD --> PIC
    PIC --> ISR
    LT --> ISR
    IPI --> ISR
    USER -->|"int 0x80 or exception"| ISR
    GDT -.->|"kernel stack if from Ring 3"| ISR
    ISR --> DISP
    DISP -->|"0x80"| SYS
    DISP -->|"14"| PF
    DISP -->|"32"| HT
    DISP -->|"0xFE"| HL
    DISP -->|"0xFB"| HP
    HL -->|"BSP: broadcastPreemptIPI"| IPI
    HT -.->|"pitTicks is polled"| AT
    SYS -->|"sys_sleep: kschedTimedPark"| AT
    AT -->|"Signal: thread is queued"| SCHED
    HP --> SCHED
    SCHED -->|"process thread resumes"| RES
    RES -->|"tssSetRSP0"| GDT
    RES -->|"back through isr_common, iretq"| USER
```

The dotted arrows are data that is read rather than calls. The timer handler does not call the dispatcher thread, and the CPU reads `RSP0` without any software taking part.

Vectors 32 to 47 are acknowledged at the PIC, the three LAPIC vectors at the LAPIC. Each handler does this itself, because the common path sends no end-of-interrupt. The full vector table is on page [4.2](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md).

## Data flow

The path that touches most of the section is the preemption of a user program on an application processor (AP).

```mermaid
sequenceDiagram
    participant T as "BSP: handleLAPICTimer"
    participant U as "AP: process A in Ring 3"
    participant I as "AP: isr_common"
    participant H as "AP: handlePreemptIPI"
    participant S as "AP: scheduler loop"
    participant R as "AP: kthreadResumeRing3Ctx"

    T->>U: broadcastPreemptIPI(), vector 0xFB
    U->>I: CPU takes RSP from TSS.RSP0, pushes the frame
    I->>H: go_interrupt_handler, handlers[0xFB]
    H->>H: lapicSendEOI(), depth and lock checks
    H->>S: kschedYield(): queue A, kschedSwitch
    S->>S: run another Ring 3 thread, if there is one
    S->>H: kschedSwitch back into A
    H->>R: reinstall CR3 and TSS.RSP0
    R-->>H: return
    H-->>I: return
    I->>U: pop registers, iretq
```

1. **Tables.** `src/main.go:main` calls `src/idt.go:idtInit`, then `src/pic.go:picRemap` and `src/pit.go:pitInit`, and only then `sti()`. Per-CPU GDTs and TSSs follow later in `src/gdt.go:gdtInit`. Each AP loads its own GDT and the shared IDT in `src/smp.go:apEntry` before it enables interrupts.
2. **Tick.** Once the shell is up, every AP has entered its scheduler and a warm-up of 150 ticks has passed, `src/lapic_timer.go:handleLAPICTimer` on the BSP calls `src/ipi.go:broadcastPreemptIPI` on each tick. The IPI goes to the APs and to the BSP itself.
3. **Entry.** The receiving CPU reads gate `0xFB`. If it was in Ring 3 it loads `RSP` from its TSS. The stub and `src/isr.S:isr_common` complete the frame, raise the depth counters and call `src/interrupt.go:go_interrupt_handler`.
4. **Decision.** `src/goroutine_irq.go:handlePreemptIPI` returns without switching if the CPU was already inside another interrupt or a system call, or holds a spinlock. Otherwise it calls `src/kthread_sched.go:kschedYield`.
5. **Switch and return.** The unfinished interrupt stays on the thread's kernel stack. When the thread is chosen again, `src/kthread_ring3.go:kthreadResumeRing3Ctx` installs its page table and its `RSP0` on the current CPU, and the interrupt ends with `iretq`.

A timed wait uses the other clock. `src/afterticks.go:kschedTimedPark` stores the deadline `pitTicks + d` and parks the thread. `src/afterticks.go:timerDispatcher`, a kernel thread on the BSP, compares all deadlines with `pitTicks` on each pass and signals the ones that are due.

## Shared data types

### `src/interrupt.go:InterruptHandler`

```go
// InterruptHandler is a function that handles a specific interrupt vector.
type InterruptHandler func(vector uint64)

// handlers is the table of registered interrupt handlers, indexed by vector.
var handlers [256]InterruptHandler

// Per-CPU last error code and frame pointer. Under SMP, each CPU
// has its own ISR context; using globals would race between CPUs.
var lastErrorCodes [maxCPUs]uint64
var lastFramePtrs  [maxCPUs]uintptr
```

Every component plugs in with `src/interrupt.go:registerHandler`. All CPUs share the one table. A handler gets only the vector number. If it needs the error code or the interrupted registers, it reads the slot of its own CPU in the other two arrays, which hold the latest entry only.

### `src/userspace.go:SyscallFrame`

```go
type SyscallFrame struct {
	R15       uintptr
	R14       uintptr
	R13       uintptr
	R12       uintptr
	R11       uintptr
	R10       uintptr
	R9        uintptr
	R8        uintptr
	RBP       uintptr
	RDI       uintptr
	RSI       uintptr
	RDX       uintptr
	RCX       uintptr
	RBX       uintptr
	RAX       uintptr
	Vector    uintptr
	ErrorCode uintptr
	RIP       uintptr
	CS        uintptr
	RFLAGS    uintptr
	RSP       uintptr
	SS        uintptr
}
```

This is the saved state of the interrupted code for every vector, not just for system calls. The CPU pushes `RIP` to `SS`, the stub supplies `Vector`, and `isr_common` pushes the rest in the reverse of this order. Registers are restored from the frame, so writing to it changes what the interrupted code sees. The system-call result travels in `RAX` this way. `CS & 3 == 3` means that Ring 3 was interrupted.

### `src/percpu.go:PerCPU`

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

The `GS` base of each CPU points at its own block, and assembly uses the byte offsets directly.

- `CPUIndex` is what `cpuID()` returns. It selects the TSS, the frame slot and the scheduler queue.
- `InterruptDepth` rises on every entry through `isr_common`, `SyscallDepth` only for vectors `0x80` and `0xFB`.
- `PreemptDisable` counts held spinlocks. The preempt handler returns early while it is above zero.
- `APICID` is the address to which IPIs for this CPU are sent.
- `WantReschedule` is written by the timer and preempt handlers, but nothing reads it.

The block as a whole is covered in [Multiprocessor Support](5-Multiprocessor-Support.md).

### `src/pit.go:pitTicks`

```go
// pitTicks is the global tick counter, incremented by the IRQ0 handler.
var pitTicks uint64
```

The kernel's only time base, in units of about 10 ms. `src/pit.go:handleTimer` on the BSP is its one writer. Any CPU may read it.

## Key design decisions

- **One entry path.** Every vector leaves the same frame, so one epilogue serves all of them and a thread switched out inside a handler can be resumed like any other thread.
- **Interrupt gates, except for system calls.** Handlers run with maskable interrupts off. Vector `0x80` becomes a trap gate in `src/idt.go:setGateDPL3`, so the timer and the keyboard still work while a system call waits.
- **A stack per thread, a TSS per CPU.** `RSP0` belongs to the CPU, the stack to the thread. The TSS therefore has to be written each time a process thread resumes, since the thread may have moved to another CPU.
- **Timekeeping and preemption are separate.** Changing the LAPIC tick does not change sleeps, and the PIT handler does not preempt.
- **The legacy PIC path is live.** The call to `src/ioapic.go:ioapicInit` is commented out in `src/main.go:main`. All device interrupts arrive on the BSP, and the drivers acknowledge the PIC.
- **System-call code is not preempted.** The depth check in `src/goroutine_irq.go:handlePreemptIPI` sees the outer entry and returns. A long system call keeps its CPU until it blocks, yields or returns.
- **Goroutine wording is historical.** The kernel is built with `scheduler: none` in `src/target.json`. Where comments speak of goroutines or `runtime.Gosched()`, the running code uses kernel threads and `kschedYield`.

Three behaviours to know before relying on this section. They were read from the code, not reproduced:

- The depth counters stay with the CPU when a thread is switched out inside a handler, so two compute-bound processes on one CPU do not keep alternating; see [4.2](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md).
- A page fault in a user program halts the CPU instead of ending the process, and exceptions other than 0 and 14 are ignored without a message; see [4.6](4-Interrupts-Timers-and-CPU-Protection/4.6-Fault-Handling-and-Panic-Output.md).
- The timer path delivers SIGALRM only to a process interrupted on the BSP, while with several CPUs the shell's children run on APs; see [4.4](4-Interrupts-Timers-and-CPU-Protection/4.4-LAPIC-Timer-and-IOAPIC.md).

Sources:

- `src/gdt.go`
- `src/idt.go`
- `src/isr.S`
- `src/interrupt.go`
- `src/goroutine_irq.go`
- `src/pic.go`
- `src/pit.go`
- `src/lapic_timer.go`
- `src/afterticks.go`
- `src/percpu.go`
- `src/userspace.go`
- `src/kthread_ring3.go`
- `src/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
