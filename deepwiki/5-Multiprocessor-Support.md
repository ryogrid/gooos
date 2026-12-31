# Multiprocessor Support

<details>
<summary>Relevant source files</summary>

- [`src/smp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/smp.go)
- [`src/trampoline.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/trampoline.S)
- [`src/percpu.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/percpu.go)
- [`src/spinlock.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/spinlock.go)
- [`src/ipi.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/ipi.go)
- [`src/preempt_config.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_config.go)
- [`src/preempt_phase.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_phase.go)
- [`src/goroutine_irq.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/goroutine_irq.go)
- [`src/lapic_timer.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/lapic_timer.go)
- [`src/kthread_sched.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_sched.go)
- [`src/kthread_ring3.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_ring3.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/elf.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/elf.go)
- [`src/stubs.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/stubs.S)

</details>

gooos starts every CPU of the machine (its tables have room for 17) and then divides the work unevenly. The bootstrap processor (BSP, CPU 0) runs all kernel service threads and the boot shell. The application processors (APs, CPU 1 and up) run only the kernel threads that host Ring 3 processes. This section covers the parts that make this work: waking the APs, giving each CPU its own data block, locking shared kernel data, interrupting another CPU, and deciding which CPU runs which thread.

Control enters in two places. At boot, `src/main.go:main` calls `src/smp.go:smpInit`, which starts the APs. They then wait until the shell reports that it is ready. After that, work reaches an AP when `src/kthread_ring3.go:kschedSpawnRing3Wrapper` queues a new process for it, and the BSP's timer asks every CPU about 100 times per second to give up its current thread. Control leaves this section when a dispatch loop switches to a thread, which is covered in [6 Kernel Threads](6-Kernel-Threads.md), and when that thread jumps to Ring 3, which is covered in [8 Processes and System Calls](8-Processes-and-System-Calls.md).

## Components

- [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md): `src/smp.go` counts APs in the ACPI tables and broadcasts INIT-SIPI-SIPI. `src/trampoline.S` takes each AP from real mode to long mode, and `src/smp.go:apEntry` finishes its setup behind three gates.
- [5.2 Per-CPU Data](5-Multiprocessor-Support/5.2-Per-CPU-Data.md): the 64-byte `src/percpu.go:PerCPU` record that `IA32_GS_BASE` points at. It answers "which CPU am I?" and holds the interrupt, system-call and spinlock counters.
- [5.3 Spinlocks and Lock Ordering](5-Multiprocessor-Support/5.3-Spinlocks-and-Lock-Ordering.md): `src/spinlock.go:Spinlock`, the documented order of the kernel locks, and the blocking events and queues built on top.
- [5.4 IPIs and Kernel Preemption](5-Multiprocessor-Support/5.4-IPIs-and-Kernel-Preemption.md): the wake-up vector `0xFC` and the preempt vector `0xFB` (`src/ipi.go`), and the handler that decides whether the interrupted thread may be switched out.
- [5.5 Uniprocessor Kernel with SMP Userspace](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md): the two constants in `src/preempt_config.go` that select the current layout, and the two tiers of ready queues that carry it out.

## Subsystem diagram

```mermaid
flowchart TD
    MAIN["src/main.go: main()"]
    SMP["src/smp.go: smpInit()"]
    TR["src/trampoline.S"]
    AE["src/smp.go: apEntry()"]
    PC["src/percpu.go: perCPUBlocks"]
    PH["src/preempt_phase.go"]
    CFG["src/preempt_config.go"]
    LT["src/lapic_timer.go: handleLAPICTimer()"]
    IPI["src/ipi.go"]
    PRE["src/goroutine_irq.go: handlePreemptIPI()"]
    SCH["src/kthread_sched.go: ready queues, loops"]
    R3["src/kthread_ring3.go: process host threads"]
    LK["src/spinlock.go"]
    ELF["src/elf.go: BSP dispatch loop"]

    MAIN --> SMP
    SMP -->|"copy, patch, INIT-SIPI-SIPI"| TR
    TR -->|"AP index, own stack"| AE
    AE -->|"percpuInitAP: GS base"| PC
    AE -->|"markAPSchedulerEntered"| PH
    AE -->|"kschedLoopRing3Only"| SCH
    MAIN -->|"setupUserspace"| ELF
    ELF -->|"kschedLoopOnce, kschedLoopRing3OnlyOnce"| SCH
    CFG -->|"uniprocessorKernel, userspaceSMP"| SCH
    CFG -->|"userspaceSMP: placement"| R3
    R3 -->|"kschedPushRing3"| SCH
    SCH -->|"remote push: gooosWakeupCPU, 0xFC"| IPI
    SCH -->|"queue locks"| LK
    LK -->|"PreemptDisable"| PC
    PH -->|"operational?"| LT
    LT -->|"BSP tick: broadcastPreemptIPI"| IPI
    IPI -->|"0xFB, all CPUs"| PRE
    PRE -->|"reads depth counters"| PC
    PRE -->|"kschedYield"| SCH
```

`setupUserspace` is in `src/userspace.go` and reaches the BSP loop in `src/elf.go:elfLoad`. The interrupt entry code between an IPI and its Go handler belongs to [4 Interrupts, Timers and CPU Protection](4-Interrupts-Timers-and-CPU-Protection.md).

## Data flow

The main path takes one AP from reset to running a user process, and then to being preempted.

```mermaid
sequenceDiagram
    participant B as "BSP main()"
    participant A as "AP apEntry()"
    participant S as "shell, on BSP"
    participant Q as "kschedQueuesRing3[k]"
    participant T as "BSP LAPIC timer"
    B->>A: INIT-SIPI-SIPI, trampoline, apEntry(index)
    A->>A: percpuInitAP, wait for gdtReady
    B->>A: gdtReady = 1, later lapicCalibratedInitCnt
    A->>A: own GDT, TSS, IDT and LAPIC timer
    B->>S: start the shell
    S->>B: sys_shell_ready sets bspBootDone = 1
    A->>Q: kschedLoopRing3Only, empty queue, hlt
    S->>Q: exec, kschedPushRing3(thread, k)
    S->>A: IPI 0xFC ends hlt
    A->>Q: kschedPopRing3(k), run process in Ring 3
    T->>A: IPI 0xFB on a later tick
    A->>Q: kschedYield puts the thread at the tail
```

1. **Start the APs.** `src/smp.go:smpInit` maps the Local APIC, reads the expected AP count from the ACPI MADT, copies the trampoline to physical `0x8000` and sends the start-up IPIs. It counts arrivals and stores the total in `src/smp.go:numCoresOnline`.
2. **Become a CPU with an identity.** In `src/trampoline.S:tramp_lm64` each AP claims an index with `lock xaddl` and loads its stack. `src/percpu.go:percpuInitAP` then points GS at slot `index + 1`, because slot 0 is the BSP.
3. **Wait for the BSP.** `src/smp.go:apEntry` spins on `gdtReady`, then on the timer calibration value, then on `bspBootDone`. The last gate opens when the shell makes system call `sys_shell_ready`, which ends in `src/main.go:bootActivatePostShellReady`.
4. **Enter the dispatcher.** `src/smp.go:apSchedulerEntry` calls `src/kthread_sched.go:kschedLoopRing3Only`. The AP pops from its own Ring 3 queue, then tries the other APs' queues, then halts.
5. **Receive a process.** `src/kthread_ring3.go:kschedSpawnRing3Wrapper` picks APs in turn. `src/kthread_sched.go:kschedPushRing3` queues the thread under a spinlock and calls `src/ipi.go:gooosWakeupCPU` if the queue belongs to another CPU.
6. **Get preempted.** On its LAPIC timer tick the BSP runs `src/ipi.go:broadcastPreemptIPI`, which sends `0xFB` to the APs and then to itself. `src/goroutine_irq.go:handlePreemptIPI` checks the per-CPU counters and calls `src/kthread_sched.go:kschedYield`. No preemption takes place until `src/preempt_phase.go:maybeEnterOperational` has seen every AP arrive and a further 150 ticks have passed.

## Shared data types

These are the types and variables that several child pages rely on.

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

- `CPUIndex` is the CPU number used everywhere: it indexes the ready queues, the TSS array and `perCPUBlocks` itself. It follows arrival order at boot, not the hardware APIC ID.
- `APICID` is the hardware address that `src/ipi.go` needs to reach this CPU. For an AP, 0 means "not known yet", and the IPI senders skip it.
- `InterruptDepth`, `SyscallDepth` and `PreemptDisable` can each veto a preemption.
- `CurrentPoolIdx` names the process thread last installed on this CPU. This is how a system call finds its process.
- The offsets are written as plain numbers in assembly, so fields cannot be moved freely. `SystemStack`, `TSSPtr` and `CurrentPML4` are not used by the current code.

The array has `maxCPUs` (17) entries: the BSP plus `src/smp.go:smpMaxAPs` (16).

### `src/spinlock.go:Spinlock`

```go
type Spinlock struct {
	locked uint32
}
```

0 means free, so a zeroed variable is a usable lock. `Acquire` turns interrupts off on this CPU and returns the old flags. The caller must hand them back to `Release`.

### `src/kthread_sched.go:kschedReadyQueue`

```go
type kschedReadyQueue struct {
	head, tail *KernelThread
	lock       Spinlock
	_pad       [64 - 24]byte // cache-line pad
}
```

There are two arrays of these, each with one queue per CPU: `src/kthread_sched.go:kschedQueues` for service threads and `src/kthread_sched.go:kschedQueuesRing3` for process hosts. APs read only the second. In the current layout only entry 0 of the first is ever filled.

### Boot handshake

```go
var gdtReady uint32
var bspBootDone uint32
var numCoresOnline uint32 = 1
```

All three are in `src/smp.go`. The BSP writes them and other code only reads them. The first two release waiting APs. `numCoresOnline` is fixed at the end of `smpInit` and bounds each later loop over CPUs: IPI fan-out, process placement and stealing.

`src/preempt_phase.go:preemptPhase` adds a second handshake in the other direction, from the APs to the BSP's timer:

```go
const (
	preemptPhaseBootInit uint32 = iota
	preemptPhaseSchedReady
	preemptPhaseOperational
)
```

The value only grows. The BSP sends preempt IPIs only in the last phase.

## Key design decisions

- **The layout is chosen at compile time.** `src/preempt_config.go` sets `uniprocessorKernel`, `userspaceSMP` and `preemptEnabled` to `true`. The code for other layouts, such as an AP loop that only halts or one that also runs service threads, is still in the tree but does not run.
- **"Uniprocessor kernel" is about thread placement, not about locking.** A process on an AP executes its own system calls there, so APs do run kernel code and do share kernel data with the BSP. See [5.5](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md).
- **The shell never leaves CPU 0.** `src/kthread_sched.go:kschedStealRing3` refuses the BSP as a source, so stealing happens only between APs.
- **Preemption has one clock.** Each CPU has its own LAPIC timer, but only the BSP's tick sends preempt requests. An AP's own tick mainly gets it out of `hlt`, so a lost wake-up IPI costs about 10 ms at most.
- **Threads are switched, not goroutines.** The kernel is built with `scheduler: none`. Comments in `src/ipi.go`, `src/goroutine_irq.go` and `src/smp.go` that speak of goroutines, `runtime.Gosched` or the TinyGo scheduler describe an earlier design.

Three findings from reading the code matter to anyone who builds on this section. None was reproduced by running the kernel.

- `src/stubs.S:spinlockAcquire` does not mark the lock as held when it had to wait first, so two CPUs can enter the same critical section. See [5.3](5-Multiprocessor-Support/5.3-Spinlocks-and-Lock-Ordering.md#contended-acquires-do-not-take-the-lock).
- The interrupt depth counter belongs to a CPU and is not saved on a thread switch, so while one thread is suspended inside a system call or the preempt handler, other threads on that CPU are not preempted. See [5.2](5-Multiprocessor-Support/5.2-Per-CPU-Data.md#depth-counters-across-a-thread-switch).
- A process that ends on an AP never returns its kernel thread slot, and there are only 32. See [5.5](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md#defects-and-mismatches-seen-in-the-code).

Related sections: [3 Boot and Kernel Initialization](3-Boot-and-Kernel-Initialization.md) for what surrounds `smpInit`, and [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md) for the scripts that boot with several CPUs.

Sources:

- `src/smp.go`
- `src/trampoline.S`
- `src/percpu.go`
- `src/spinlock.go`
- `src/ipi.go`
- `src/preempt_config.go`
- `src/preempt_phase.go`
- `src/goroutine_irq.go`
- `src/lapic_timer.go`
- `src/kthread_sched.go`
- `src/kthread_ring3.go`
- `src/main.go`
- `src/elf.go`
- `src/stubs.S`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
