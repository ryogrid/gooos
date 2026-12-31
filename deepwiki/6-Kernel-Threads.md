# Kernel Threads

<details>
<summary>Relevant source files</summary>

- [`src/kthread.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread.go)
- [`src/kthread_lifecycle.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_lifecycle.go)
- [`src/kthread_sched.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_sched.go)
- [`src/kthread_switch.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_switch.S)
- [`src/kthread_pool.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_pool.go)
- [`src/kthread_event.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_event.go)
- [`src/kthread_queue.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_queue.go)
- [`src/kthread_ring3.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_ring3.go)
- [`src/afterticks.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/afterticks.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/elf.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/elf.go)
- [`src/smp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/smp.go)
- [`src/goroutine_irq.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/goroutine_irq.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`src/preempt_config.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_config.go)

</details>

A kernel thread is the unit of execution inside the gooos kernel. The kernel is built with TinyGo's `scheduler: none` (`src/target.json`), so there is no goroutine scheduler in Ring 0. gooos supplies its own threads instead: a fixed pool of 32 `KernelThread` records with embedded 16 KiB stacks, a context switch in assembly, two ready queues per CPU, and a few blocking primitives built on them. Everything in the kernel that has to wait runs this way. That covers the service threads (`fsTask`, `timerDispatcher`, the network loops) and the threads that each carry one Ring 3 process.

Control enters the subsystem in three ways. Boot code and process creation spawn threads. System calls and service loops park or yield. The preempt IPI forces a running thread to yield. Control leaves it when a dispatch loop switches into a thread, and for a process host that goes on to user mode through `iretq`. The dispatch loops themselves are called from outside this section: the bootstrap processor (BSP, CPU 0) pumps its queues from `src/elf.go:elfLoad`, and each application processor (AP) enters `src/kthread_sched.go:kschedLoopRing3Only` at the end of its start-up.

## Components

- [6.1 KernelThread Types and Stack Pool](6-Kernel-Threads/6.1-KernelThread-Types-and-Stack-Pool.md): the thread record, its states and stack layout, the boot-time offset check, and the allocator for the 32 static slots (`src/kthread.go`, `src/kthread_pool.go`).
- [6.2 Spawn, Park, Wake and Exit](6-Kernel-Threads/6.2-Spawn-Park-Wake-and-Exit.md): the forged first register frame, `kschedSwitch`, and how a thread leaves and rejoins the ready queues (`src/kthread_lifecycle.go`, `src/kthread_switch.S`).
- [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md): the service tier and the Ring 3 tier, the four dispatch loops, placement, stealing between APs, and the boot smoke test (`src/kthread_sched.go`, `src/kthread_smoke.go`).
- [6.4 KEvent and Request Queues](6-Kernel-Threads/6.4-KEvent-and-Request-Queues.md): the one-shot event and the bounded queues that carry file requests and UDP datagrams (`src/kthread_event.go`, `src/kthread_queue.go`).
- [6.5 Hosting Ring 3 Processes](6-Kernel-Threads/6.5-Hosting-Ring-3-Processes.md): how a process is bound to one thread, and how CR3 and the TSS stack pointer are restored on each resume (`src/kthread_ring3.go`, `src/process.go`).

## Subsystem diagram

```mermaid
flowchart TD
    BOOT["main.go, net.go, tcp.go, tcp_retx.go, afterticks.go: service spawns"] -->|"kschedSpawnAt"| LIFE["kthread_lifecycle.go: spawn, wake, exit"]
    PROC["elf.go, process.go: elfLoad, elfSpawn"] -->|"kschedSpawnRing3Wrapper, ...OnBSP"| R3["kthread_ring3.go: kthreadHostedProc"]
    R3 -->|"kschedSpawnInternal"| LIFE
    LIFE -->|"kthreadPoolAlloc"| POOL["kthread_pool.go: kthreadPool, 32 slots"]
    LIFE -->|"kschedPush"| SQ[("kschedQueues: service tier")]
    R3 -->|"kschedPushRing3"| RQ[("kschedQueuesRing3: Ring 3 tier")]
    LIFE -->|"kschedWake of a process host"| RQ
    PUMP["elf.go pump on CPU 0: kschedLoopOnce, kschedLoopRing3OnlyOnce(0)"] -->|"pops"| SQ
    PUMP -->|"pops queue 0"| RQ
    APL["smp.go: apSchedulerEntry, kschedLoopRing3Only on each AP"] -->|"pops own queue, steals from other APs"| RQ
    PUMP --> SW["kthread_switch.S: kschedSwitch"]
    APL --> SW
    SW -->|"loads SavedRSP"| THR["running KernelThread"]
    THR -->|"Wait, Push, Pop: park"| SYNC["kthread_event.go, kthread_queue.go"]
    SYNC -->|"Signal, Push, Pop: kschedWake"| LIFE
    IPI["goroutine_irq.go: handlePreemptIPI"] -->|"kschedYield: requeue and switch out"| THR
    THR -->|"ring3WrapperKT: jumpToRing3"| USER["Ring 3 process"]
    USER -->|"int 0x80, on the host's kernel stack"| THR
```

## Data flow

### Start-up

1. `src/afterticks.go:afterTicksInit`, called from `main`, runs `src/kthread_sched.go:kschedInit` and spawns the first thread, `timerDispatcher`. `kschedInit` checks the struct layout with `src/kthread.go:checkKernelThreadOffset` and returns early on later calls.
2. `main` spawns `fsTask`. If the network card was found, the TCP and network threads are spawned as well. All of them go to CPU 0, because `src/kthread_lifecycle.go:kschedSpawnAt` overrides the target while `src/preempt_config.go:uniprocessorKernel` is true. At this point the threads are only queued.
3. `src/elf.go:elfLoad` reads the shell binary from `fsTask`. The boot code is not a thread and cannot park, so `src/kthread_event.go:Wait` calls `kschedLoopOnce` until the reply is there. These are the first dispatches.
4. `elfLoad` spawns the shell's host on CPU 0 and becomes the BSP's dispatcher. It alternates one service-tier dispatch with one Ring 3 dispatch until the shell exits.
5. The APs join last. They spin in `src/smp.go:apEntry` until the running shell reports ready through a system call and `src/main.go:bootActivatePostShellReady` sets `bspBootDone`. Each AP then calls `src/smp.go:apSchedulerEntry` and, with `src/preempt_config.go:userspaceSMP` set, stays in `kschedLoopRing3Only`.

### A blocking system call

The main path in steady state is dispatch, park, wake, dispatch. This example follows a program on AP `n` that calls `sys_sleep`:

```mermaid
sequenceDiagram
    participant H as "process host (AP n)"
    participant TL as "timerList + KEvent"
    participant L as "kschedLoopRing3Only(n)"
    participant TD as "timerDispatcher (CPU 0)"
    participant Q as "kschedQueuesRing3[n]"

    H->>H: int 0x80, sysSleepHandler on the host's kernel stack
    H->>TL: kschedTimedPark(ticks): store deadline and event
    H->>TL: ev.Wait(): link into waiters, State = Parked
    H->>L: kschedSwitch(bootstrap[n], host)
    L->>L: dispatch another host, or steal, or hlt
    TD->>TL: scan finds the deadline reached
    TD->>TL: ev.Signal(): flag = 1, detach waiters
    TD->>Q: kschedWake, kschedPushRing3(host, OwnerCPU), State = Runnable
    TD->>L: gooosWakeupCPU(n): IPI 0xFC ends hlt
    L->>Q: kschedPopRing3(n)
    L->>H: kschedSwitch(host, bootstrap[n])
    H->>H: kthreadResumeRing3Ctx(): CR3, TSS.RSP0
    H->>H: Wait() sees flag = 1, handler returns, iretq
```

1. `src/userspace.go:sysSleepHandler` runs on the host thread's own stack and calls `src/afterticks.go:kschedTimedPark`, which registers a `KEvent` with a deadline.
2. `src/kthread_event.go:Wait` links the thread into the event, marks it `KStateParked`, drops the event lock and switches to `src/kthread_sched.go:kschedBootstrap` for this CPU. The thread is now on no ready queue.
3. The loop behind that bootstrap context gets control back from its own earlier `kschedSwitch` call and looks for other work.
4. On the BSP, `src/afterticks.go:timerDispatcher` finds the entry due and calls `Signal`. `src/kthread_lifecycle.go:kschedWake` sees in `src/kthread_ring3.go:kthreadHostedProc` that the thread hosts a process and pushes it to the Ring 3 tier of its `OwnerCPU`.
5. The push targets a remote CPU, so it also sends a wake-up IPI. The AP pops the host, or another idle AP steals it first.
6. The host continues after its `kschedSwitch`. Before anything else, `src/kthread_ring3.go:kthreadResumeRing3Ctx` reinstalls the process's page tables and trap stack on whichever CPU this is. `Wait` then re-tests the flag and returns.

File reads by name follow the same shape with `fsReqQueue` and `fsTask` in place of the timer list. That sequence is in [6.4](6-Kernel-Threads/6.4-KEvent-and-Request-Queues.md).

### Preemption and exit

- A thread that never blocks is interrupted by the preempt IPI (vector 0xFB). `src/goroutine_irq.go:handlePreemptIPI` calls `src/kthread_sched.go:kschedYield`, which queues the thread at the tail of the current CPU's queue and switches to the bootstrap context. The interrupt frame waits on the thread's stack until its next turn.
- A process ends in `src/process.go:processExit`, which clears the side-table entry and calls `src/kthread_lifecycle.go:kschedExit`. The thread marks itself `KStateExiting` and switches away for good. Its slot has to be freed by the dispatcher, because the thread is still standing on the stack inside it. Service threads loop forever in normal operation and do not take this path.

## Shared data types

### `src/kthread.go:KernelThread`

```go
type KernelThread struct {
	SavedRSP uintptr // offset 0:  parked RSP
	State    uint32  // offset 8:  KState
	OwnerCPU uint32  // offset 12: last / current CPU index
	// ...
	Stack KernelStack
	// ...
	Name [16]byte
	// ...
	Entry func()
	// ...
	WakeLink *KernelThread
	// ...
	ParkLock *Spinlock
	// ...
	Quantum uint32
	// ...
	ExitCode uintptr
	// ...
	Slot int32
	// ...
	Used uint32
}
```

Four fields carry most of the design:

- `SavedRSP` is the entire saved context. Registers, flags and the return address lie on the thread's stack, and this field points to them while the thread is switched out.
- `OwnerCPU` is the CPU the thread last ran on or was queued for. A wake-up sends it back there.
- `WakeLink` is the only `next` pointer. Ready queues, event waiters and queue waiters all use it, so a thread may be on one list at a time.
- `Slot` is the pool index. It also keys `kthreadHostedProc`, which separates process hosts from service threads.

`Quantum` and `ParkLock` are written but influence nothing in the current code.

### `src/kthread.go:KState`

```go
const (
	KStateNew       KState = 0 // spawned, not yet enqueued
	KStateRunnable  KState = 1 // on a ready queue
	KStateRunning   KState = 2 // currently executing on some CPU
	KStateParked    KState = 3 // waiting on a sync primitive (§03)
	KStatePreempted KState = 4 // timer ISR demanded a switch; see §04
	KStateExiting   KState = 5 // terminal; slot to be reclaimed
)
```

`KStatePreempted` is never assigned. A preempted thread becomes `KStateRunnable`.

### `src/kthread.go:KernelStack`

```go
type KernelStack struct {
	Canary uintptr                   // sentinel; checked by kschedExit
	Pad    [kernelStackWords]uintptr // actual stack bytes
	Top    uintptr                   // &Pad[len-1]+8 after Init
}
```

The stack is embedded in the thread, so both share one pool slot. For a process host, the address of `Top` is also the stack pointer that the CPU loads on a trap from Ring 3. The canary is compared in `src/kthread_pool.go:kthreadPoolFree`, not in `kschedExit` as the comment says.

### `src/kthread_sched.go:kschedReadyQueue`

```go
type kschedReadyQueue struct {
	head, tail *KernelThread
	lock       Spinlock
	_pad       [64 - 24]byte // cache-line pad
}
```

A FIFO threaded through `WakeLink`. There are two arrays of these with one entry per CPU, `kschedQueues` and `kschedQueuesRing3`. Next to them, `kschedRunning[cpu]` names the thread executing on a CPU. It is `nil` while a dispatch loop or boot code runs, which is how kernel code asks "may I park here?".

### `src/kthread_event.go:KEvent`

```go
type KEvent struct {
	lock    Spinlock
	flag    uint32
	waiters *KernelThread
}
```

A latch: `Signal` sets `flag` and wakes the list, and a later `Wait` returns at once. The zero value is ready to use. The two queue types are quoted in [6.4](6-Kernel-Threads/6.4-KEvent-and-Request-Queues.md).

## Key design decisions

- **Every switch goes through the bootstrap context.** A thread never switches directly to another thread. It returns to the per-CPU loop, which picks the next one. `kschedBootstrap[cpu]` is that loop's saved stack pointer.
- **Service threads run on CPU 0 only, processes on the APs.** The boot shell is the exception: its host stays on CPU 0 and is never stolen. Programs it starts are spread over the APs, or stay on CPU 0 when it is the only CPU.
- **Two tiers follow from that split.** APs never pop `kschedQueues`. `kschedYield` and `kschedWake` therefore have to test `kthreadHostedProc` each time, or a process would be queued where no AP looks.
- **The resumed thread restores its own CPU state.** `kschedSwitch` leaves CR3, `TSS.RSP0` and the per-CPU block alone. Each live switch-out site calls `kthreadResumeRing3Ctx` right after the switch returns. New blocking code must do the same.
- **`cpuID()` is only valid until the next switch.** A process host may resume on a different CPU.
- **Threads are never allocated on the heap.** The pool is a global of 32 slots shared by services and processes. An empty pool halts the CPU in `src/kthread_lifecycle.go:kthreadPoolExhaustedPanic` instead of failing the spawn.
- **Preemption is by timer tick, not by quantum.** Each accepted preempt IPI causes one yield. The conditions for accepting it are in [4 Interrupts, Timers and CPU Protection](4-Interrupts-Timers-and-CPU-Protection.md).
- **Comments lag behind the code.** Several still describe goroutines sharing the CPU with these threads, `kschedLoop` as the main loop, or the entry pointer in `%r12`. `kschedLoop`, `kschedSpawn` and `kschedPark` have no caller that runs in the committed configuration. The child pages mark such places.

### Know before relying on it

These findings come from reading the code and were not reproduced by running it.

- A process that exits on an AP does not give its slot back, so the pool drains as programs are run on a multiprocessor machine ([6.1](6-Kernel-Threads/6.1-KernelThread-Types-and-Stack-Pool.md#slots-of-threads-that-exit-on-an-ap)).
- A preempt IPI that lands between "marked parked" and "switched out" can make a service thread lose its wake-up for good ([6.2](6-Kernel-Threads/6.2-Spawn-Park-Wake-and-Exit.md#defects-and-gaps-read-from-the-code)).
- A process host becomes visible to other APs shortly before its stack pointer has been saved, which leaves a window for a steal with a stale context ([6.3](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md#problems-visible-in-the-code)).

## Related sections

- [3 Boot and Kernel Initialization](3-Boot-and-Kernel-Initialization.md) for the order in which `main` starts these pieces
- [5 Multiprocessor Support](5-Multiprocessor-Support.md) for AP start-up, per-CPU data, IPIs and spinlocks
- [8 Processes and System Calls](8-Processes-and-System-Calls.md) for the `Process` type and the system call handlers

Sources:

- `src/kthread.go`
- `src/kthread_lifecycle.go`
- `src/kthread_sched.go`
- `src/kthread_switch.S`
- `src/kthread_pool.go`
- `src/kthread_event.go`
- `src/kthread_queue.go`
- `src/kthread_ring3.go`
- `src/afterticks.go`
- `src/main.go`
- `src/elf.go`
- `src/smp.go`
- `src/goroutine_irq.go`
- `src/userspace.go`
- `src/preempt_config.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
