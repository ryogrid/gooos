# Glossary

<details>
<summary>Relevant source files</summary>

- [`GLOSSARY.md`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/GLOSSARY.md)
- [`src/kthread.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread.go)
- [`src/kthread_pool.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_pool.go)
- [`src/kthread_sched.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_sched.go)
- [`src/kthread_ring3.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_ring3.go)
- [`src/kthread_event.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_event.go)
- [`src/kthread_queue.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_queue.go)
- [`src/preempt_config.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_config.go)
- [`src/smp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/smp.go)
- [`src/process.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/process.go)
- [`src/fs.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/fs.go)
- [`user/cmd/sh/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/main.go)

</details>

This page defines the words this wiki uses without explaining them each time: names that mean something particular in gooos (kthread, Ring-3 host, service tier, fsTask), general terms that gooos uses in a narrower way than usual (task, runqueue, pool), and the abbreviations from `GLOSSARY.md` that appear in the kernel, the user programs or the scripts. Each entry gives a short meaning and the page with the details. `GLOSSARY.md` itself was written for the project's documentation as a whole, and part of it describes earlier or planned states; [the last section](#where-glossarymd-and-the-code-differ) lists the entries that do not match the code.

## Responsibilities

- Give one meaning per term, checked against the code rather than against comments.
- Say which of two similar words is meant (kernel thread or goroutine, service tier or Ring-3 tier, pool slot or descriptor slot).
- Mark names that are still in the tree but not part of the running system as *legacy*.
- Point to the page that explains the mechanism.

## Processing flow

Most project-specific terms belong to two paths: starting a process, and waiting inside a system call. The diagrams show where each term sits.

A shell command becomes a process on an AP:

```mermaid
flowchart TD
    SH["sh: gooos.Spawn / gooos.Exec"] -->|"int 0x80"| DISP["syscallDispatch(SyscallFrame)"]
    DISP --> SPAWN["elfSpawn: Process, PID, per-process PML4"]
    SPAWN --> HOST["kschedSpawnRing3Wrapper"]
    HOST -->|"takes a pool slot"| POOL[("kthreadPool, 32 slots")]
    HOST -->|"records the hosted process"| TABLE[("kthreadHostedProc[slot]")]
    HOST -->|"kschedPushRing3 and wakeup IPI"| TIER[("Ring-3 tier: kschedQueuesRing3[AP]")]
    TIER --> LOOP["AP loop: kschedLoopRing3Only"]
    LOOP -->|"kschedSwitch"| WRAP["Ring-3 host: ring3WrapperKT"]
    WRAP -->|"jumpToRing3"| PROG["user program in Ring 3"]
```

A process that reads a file through `sys_fs_read` waits for a service thread:

```mermaid
sequenceDiagram
    participant H as "Ring-3 host (any CPU)"
    participant Q as "fsReqQ (request queue)"
    participant F as "fsTask (service thread, BSP)"
    participant E as "KEvent in the fsRequest"
    H->>Q: fsSendRead, Push(req)
    Q->>F: kschedWake, service tier of CPU 0
    H->>E: req.ev.Wait(), park
    F->>F: fsRead(name)
    F->>E: req.ev.Signal()
    E->>H: kschedWake, Ring-3 tier of the host's CPU
    H->>H: kthreadResumeRing3Ctx, copy result to user memory
```

## Threads and scheduling

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **kernel thread**, **kthread** | A schedulable unit of kernel code owned by gooos, not by TinyGo: one `src/kthread.go:KernelThread` record with its own 16 KiB stack. After boot, all kernel work that can block runs on one. | [6.1 KernelThread Types and Stack Pool](6-Kernel-Threads/6.1-KernelThread-Types-and-Stack-Pool.md) |
| **goroutine** | Exists only in user programs, whose target file selects TinyGo's `tasks` scheduler. The kernel is built with `scheduler: none`; kernel comments that say "goroutine" usually mean what is now a kthread. | [2.2 TinyGo Runtime Patch](2-Build-System-and-Toolchain/2.2-TinyGo-Runtime-Patch.md), [11.1 Program Startup and Runtime Hooks](11-Userspace-Runtime-and-SDK/11.1-Program-Startup-and-Runtime-Hooks.md) |
| **task** | Ambiguous in comments. TinyGo's own `task.Task` record belongs to goroutines. In `fsTask` it is just part of a name; `fsTask` is a kthread. | [6 Kernel Threads](6-Kernel-Threads.md) |
| **pool slot** | One of the 32 entries of `src/kthread_pool.go:kthreadPool`. The slot holds the thread record and its stack, and the slot number is also the key into `kthreadHostedProc` and `procByPoolSlot`. A process stores it as `poolIdx`, a CPU as `CurrentPoolIdx`. Read from the code, not run: a host that exits on an AP does not give its slot back. | [6.1 KernelThread Types and Stack Pool](6-Kernel-Threads/6.1-KernelThread-Types-and-Stack-Pool.md) |
| **Ring-3 stack pool** | *Legacy.* A second set of 32 kernel stacks in `src/ring3_pool.go`, meant for the goroutine-hosted processes of an earlier design. The stacks are still allocated at boot, but nothing live acquires one. | [6.5 Hosting Ring 3 Processes](6-Kernel-Threads/6.5-Hosting-Ring-3-Processes.md) |
| **service thread** | A kthread that runs a kernel job forever, for example `fsTask`, `timerDispatcher` or `netRxLoop`. All of them are on CPU 0. | [5.5 Uniprocessor Kernel with SMP Userspace](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md) |
| **Ring-3 host** | A kthread whose only job is to carry one user process. It enters Ring 3 from `src/kthread_ring3.go:ring3WrapperKT`, and the process's system calls and interrupts run on that thread's stack. | [6.5 Hosting Ring 3 Processes](6-Kernel-Threads/6.5-Hosting-Ring-3-Processes.md) |
| **service tier** | The ready queues `src/kthread_sched.go:kschedQueues`. With the committed flags only the entry of CPU 0 is used. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **Ring-3 tier** | The parallel set `src/kthread_sched.go:kschedQueuesRing3`, holding only Ring-3 hosts. APs serve this tier and nothing else. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **ready queue**, **runqueue** | A first-in, first-out list of runnable kthreads, one per CPU and tier. "Runqueue" is also TinyGo's word for its goroutine queue. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **bootstrap context** | `src/kthread_sched.go:kschedBootstrap`, one record per CPU that stands for the dispatch loop itself. A thread that gives up the CPU switches to it. It has no pool slot. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **BSP pump**, **combined pump** | The loop at the end of `src/elf.go:elfLoad`. While the boot shell lives, it alternates one dispatch from the service tier and one from the Ring-3 tier of CPU 0. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **pin** | To place a thread on a fixed CPU with `kschedSpawnAt`. Under `uniprocessorKernel` that function always uses CPU 0, whatever the caller asks for. | [5.5 Uniprocessor Kernel with SMP Userspace](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md) |
| **park** / **wake** | Park: record the thread as `KStateParked`, usually on a wait list, and switch away. Wake (`src/kthread_lifecycle.go:kschedWake`): put it back on the queue of the CPU it last ran on. | [6.2 Spawn, Park, Wake and Exit](6-Kernel-Threads/6.2-Spawn-Park-Wake-and-Exit.md) |
| **yield** | Stay runnable but go to the back of the queue: `src/kthread_sched.go:kschedYield`. | [6.2 Spawn, Park, Wake and Exit](6-Kernel-Threads/6.2-Spawn-Park-Wake-and-Exit.md) |
| **steal** | An idle AP takes a Ring-3 host from another AP's queue (`src/kthread_sched.go:kschedStealRing3`). CPU 0 is never a source. Stealing on the service tier is switched off. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **quantum** | Two unrelated things. `KernelThread.Quantum` is set to 10 at each dispatch and never counted down. `Process.UserQuantumTicks` is real: the number of ticks between SIGALRM deliveries. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md), [8.5 User Signals and User Preemption](8-Processes-and-System-Calls/8.5-User-Signals-and-User-Preemption.md) |
| **KEvent** | A one-shot event (`src/kthread_event.go:KEvent`). `Wait` parks until someone calls `Signal`, and a `Wait` after `Signal` returns at once. It is how a kthread waits for a timer or for a reply from `fsTask`. | [6.4 KEvent and Request Queues](6-Kernel-Threads/6.4-KEvent-and-Request-Queues.md) |
| **request queue** | A fixed-size ring in `src/kthread_queue.go` with many producers and one consumer (MPSC). `fsReqQueue` holds 8 file requests, `udpDgramQueue` 16 datagrams. A full queue parks the producer unless it used `TryPush`. | [6.4 KEvent and Request Queues](6-Kernel-Threads/6.4-KEvent-and-Request-Queues.md) |
| **canary** | A constant word at the low end of a kthread stack. If it has changed when the slot is freed, the kernel prints a message and halts. | [6.1 KernelThread Types and Stack Pool](6-Kernel-Threads/6.1-KernelThread-Types-and-Stack-Pool.md) |

## CPUs, interrupts and time

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **BSP** (bootstrap processor) | The CPU that boots, always CPU index 0. It runs all service threads, the boot shell and the device interrupt handlers. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md) |
| **AP** (application processor) | Any other CPU, index 1 and up. It runs Ring-3 hosts from the Ring-3 tier and halts when it finds none. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md), [5.5 Uniprocessor Kernel with SMP Userspace](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md) |
| **SMP** | Several CPUs sharing one memory. In gooos: user processes on several CPUs, kernel services on one. | [5.5 Uniprocessor Kernel with SMP Userspace](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md) |
| **uniprocessor kernel** | The state set by `src/preempt_config.go:uniprocessorKernel`: kernel services are scheduled only on the BSP. System calls of processes on APs still execute kernel code there. | [5.5 Uniprocessor Kernel with SMP Userspace](5-Multiprocessor-Support/5.5-Uniprocessor-Kernel-with-SMP-Userspace.md) |
| **trampoline** | The 16-bit start-up code in `src/trampoline.S`, copied to physical address 0x8000, that takes an AP to 64-bit mode. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md) |
| **INIT, SIPI** | The two interrupt types that start an AP. gooos broadcasts INIT, then SIPI twice. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md) |
| **per-CPU block** | One `src/percpu.go:PerCPU` record per CPU, reached through the GS segment. | [5.2 Per-CPU Data](5-Multiprocessor-Support/5.2-Per-CPU-Data.md) |
| **tick** | One PIT interrupt, 10 ms, counted in `pitTicks`. Timed waits in the kernel are given in ticks. | [4.3 PIC and PIT](4-Interrupts-Timers-and-CPU-Protection/4.3-PIC-and-PIT.md) |
| **PIT** | The legacy timer chip, set to 100 Hz. It drives `pitTicks`; preemption is driven by the LAPIC timer instead. | [4.3 PIC and PIT](4-Interrupts-Timers-and-CPU-Protection/4.3-PIC-and-PIT.md) |
| **PIC** (8259) | The legacy interrupt controller. It is the live route for timer, keyboard and network interrupts, passed to the BSP through its LAPIC. | [4.3 PIC and PIT](4-Interrupts-Timers-and-CPU-Protection/4.3-PIC-and-PIT.md) |
| **LAPIC** | The interrupt controller inside each CPU: a 100 Hz timer, IPIs and EOI. | [4.4 LAPIC Timer and IOAPIC](4-Interrupts-Timers-and-CPU-Protection/4.4-LAPIC-Timer-and-IOAPIC.md) |
| **IOAPIC** | The modern replacement for the PIC. The driver exists in `src/ioapic.go`, but the call in `src/main.go:main` is commented out. | [4.4 LAPIC Timer and IOAPIC](4-Interrupts-Timers-and-CPU-Protection/4.4-LAPIC-Timer-and-IOAPIC.md) |
| **LINT0, LINT1, ExtINT, LVT** | LAPIC input pins and the table that configures them. LINT0 in ExtINT mode is what lets PIC interrupts reach the BSP; APs mask both pins. | [4.4 LAPIC Timer and IOAPIC](4-Interrupts-Timers-and-CPU-Protection/4.4-LAPIC-Timer-and-IOAPIC.md) |
| **APIC ID** | The hardware number of a CPU's LAPIC, needed to address an IPI. It is not the CPU index; each per-CPU block stores its own. | [5.2 Per-CPU Data](5-Multiprocessor-Support/5.2-Per-CPU-Data.md) |
| **ICR** | Two registers with the same abbreviation: the LAPIC's Interrupt Command Register (sends IPIs) and the e1000's Interrupt Cause Read register. | [5.4 IPIs and Kernel Preemption](5-Multiprocessor-Support/5.4-IPIs-and-Kernel-Preemption.md), [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md) |
| **IPI** | An interrupt from one CPU to another. gooos uses vector 0xFC (*wakeup*: leave `hlt` and look at the queue) and 0xFB (*preempt*: yield if safe). | [5.4 IPIs and Kernel Preemption](5-Multiprocessor-Support/5.4-IPIs-and-Kernel-Preemption.md) |
| **IRQ** | A device interrupt line. IRQ0 is the PIT (vector 32), IRQ1 the keyboard (vector 33). | [4.3 PIC and PIT](4-Interrupts-Timers-and-CPU-Protection/4.3-PIC-and-PIT.md) |
| **ISR** | Interrupt service routine: a stub in `src/isr.S` that saves the registers and calls `src/interrupt.go:go_interrupt_handler`. | [4.2 IDT, ISR Stubs and Dispatch](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md) |
| **EOI** | End of interrupt, the acknowledgement a handler sends to the PIC or LAPIC. | [4.2 IDT, ISR Stubs and Dispatch](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md) |
| **IDT** | The table of 256 gates from vector to stub, shared by all CPUs. The register that points to it is the IDTR. | [4.2 IDT, ISR Stubs and Dispatch](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md) |
| **GDT, TSS, RSP0** | The segment table, the per-CPU task state segment and its field with the stack for entries from Ring 3. RSP0 is rewritten whenever a Ring-3 host is resumed. | [4.1 GDT and Task State Segments](4-Interrupts-Timers-and-CPU-Protection/4.1-GDT-and-Task-State-Segments.md) |
| **DPL, RPL** | Privilege levels in a descriptor and in a selector. The gate for vector 0x80 gets DPL 3 so that user code may use it; the low two bits of a saved CS tell whether Ring 3 was interrupted. | [4.1 GDT and Task State Segments](4-Interrupts-Timers-and-CPU-Protection/4.1-GDT-and-Task-State-Segments.md), [4.2 IDT, ISR Stubs and Dispatch](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md) |
| **NMI** | Non-maskable interrupt, vector 2. It has a stub but no registered handler. | [4.2 IDT, ISR Stubs and Dispatch](4-Interrupts-Timers-and-CPU-Protection/4.2-IDT-ISR-Stubs-and-Dispatch.md) |
| **CLI, STI, HLT** | Instructions that block interrupts, allow them again, and stop the CPU until the next one. An idle AP runs `sti`, `hlt`, `cli` in a loop. | [3.3 Assembly Primitives](3-Boot-and-Kernel-Initialization/3.3-Assembly-Primitives.md), [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **safe point** | The conditions `src/goroutine_irq.go:handlePreemptIPI` checks before it yields: not nested in another interrupt, no spinlock held, no system call in progress. | [5.4 IPIs and Kernel Preemption](5-Multiprocessor-Support/5.4-IPIs-and-Kernel-Preemption.md) |
| **preempt phase** | Start-up gate in `src/preempt_phase.go`. Preempt IPIs begin only after the shell has reported ready and every AP has entered its scheduler, plus 150 ticks. | [5.4 IPIs and Kernel Preemption](5-Multiprocessor-Support/5.4-IPIs-and-Kernel-Preemption.md) |
| **ShellReady** | System call 38, which the shell makes at start. The first call releases the APs, which wait for `bspBootDone`. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md), [12.1 Shell](12-User-Programs/12.1-Shell.md) |
| **timer wheel**, **afterTicks** | The list of up to 256 pending deadlines in `src/afterticks.go`, scanned by the `timerDispatcher` thread. Despite the name it is a flat array. Kthreads use `kschedTimedPark`; `afterTicks`, which returns a channel, is the older form. | [4.5 Timed Waits with afterTicks](4-Interrupts-Timers-and-CPU-Protection/4.5-Timed-Waits-with-afterTicks.md) |
| **spinlock**, **lock rank** | `src/spinlock.go:Spinlock` disables interrupts and spins on `xchg`. The rank is the lock's place in the documented order; code that holds rank N must not take a lower rank. | [5.3 Spinlocks and Lock Ordering](5-Multiprocessor-Support/5.3-Spinlocks-and-Lock-Ordering.md) |
| **TSO** | Total store order, the x86 memory-ordering rule. The keyboard ring relies on it to work without locks. | [9.4 Keyboard Input](9-Files-Pipes-and-Console-I-O/9.4-Keyboard-Input.md) |

## Boot and memory

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **GRUB, Multiboot** | The boot loader and the header format by which it recognises the kernel. The build checks the header with `grub-file`. | [3.1 Multiboot Entry and Long Mode Setup](3-Boot-and-Kernel-Initialization/3.1-Multiboot-Entry-and-Long-Mode-Setup.md) |
| **long mode, EFER, LME, PAE** | 64-bit mode, the register and bit that enable it, and the paging extension it requires. Set in `src/boot.S`, and for APs in `src/trampoline.S`. | [3.1 Multiboot Entry and Long Mode Setup](3-Boot-and-Kernel-Initialization/3.1-Multiboot-Entry-and-Long-Mode-Setup.md) |
| **CR0, CR2, CR3, CR4** | Control registers: paging on, address of the last page fault, physical address of the active PML4, PAE. | [3.1 Multiboot Entry and Long Mode Setup](3-Boot-and-Kernel-Initialization/3.1-Multiboot-Entry-and-Long-Mode-Setup.md), [4.6 Fault Handling and Panic Output](4-Interrupts-Timers-and-CPU-Protection/4.6-Fault-Handling-and-Panic-Output.md) |
| **PML4, PDP, PD, PT, PTE** | The four levels of x86-64 page tables, from the top down, and a single entry. | [7.1 Page Allocator and Page Mapping](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md) |
| **identity map** | The first 1 GiB, mapped at boot with 2 MiB pages so that virtual and physical addresses are equal. All address spaces share it. User addresses start above it. | [7.1 Page Allocator and Page Mapping](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md), [7.2 Per-Process Address Spaces](7-Memory-Management/7.2-Per-Process-Address-Spaces.md) |
| **boot PML4** | The page tables the kernel booted with (`src/proc_pml4.go:bootPML4`). The boot shell uses them; other processes have their own, and `processExit` returns to them before it frees a process's PML4. | [7.2 Per-Process Address Spaces](7-Memory-Management/7.2-Per-Process-Address-Spaces.md) |
| **bump allocator, free stack** | The two halves of `src/vm.go:allocPage`: freed pages are reused last-in, first-out, otherwise the next unused address is taken. | [7.1 Page Allocator and Page Mapping](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md) |
| **TLB** | The CPU's cache of address translations. `unmapPage` drops one entry with `invlpg`, and a CR3 write drops all non-global ones. There is no cross-CPU flush. | [7.1 Page Allocator and Page Mapping](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md) |
| **conservative GC** | Garbage collection that treats any word that looks like a heap address as a pointer. Kernel (4 MiB heap) and user programs (1 MiB heap) both use it. | [7.3 Heap and Conservative GC](7-Memory-Management/7.3-Heap-and-Conservative-GC.md) |
| **globals range** | The bytes from `_globals_start` to `_globals_end`, which the collector scans for roots. The build verifies that the important variables lie inside it. | [2.4 Build-Time Safety Checks](2-Build-System-and-Toolchain/2.4-Build-Time-Safety-Checks.md), [7.3 Heap and Conservative GC](7-Memory-Management/7.3-Heap-and-Conservative-GC.md) |
| **BSS** | Zero-initialised data. The kthread pool and the file system live there, not on the heap. | [2.1 Makefile Targets and Kernel Linking](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md) |
| **MMIO, PCD, PWT** | Device registers accessed as memory, and the page flags that switch caching off for them. | [7.1 Page Allocator and Page Mapping](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md), [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md) |
| **ACPI, RSDP, RSDT, MADT** | Firmware tables, listed here in the order in which `src/smp.go` follows them. gooos takes from them the number of APs to expect and the IOAPIC address. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md) |
| **BDA, EBDA** | BIOS memory areas, used only to search for the RSDP. | [5.1 Application Processor Discovery and Boot](5-Multiprocessor-Support/5.1-Application-Processor-Discovery-and-Boot.md) |
| **MSR** | Model-specific register, accessed with `rdmsr` and `wrmsr`; used for EFER and the GS base. | [3.3 Assembly Primitives](3-Boot-and-Kernel-Initialization/3.3-Assembly-Primitives.md), [5.2 Per-CPU Data](5-Multiprocessor-Support/5.2-Per-CPU-Data.md) |

## Processes and system calls

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **Ring 0, Ring 3** | Kernel and user privilege level. | [4.1 GDT and Task State Segments](4-Interrupts-Timers-and-CPU-Protection/4.1-GDT-and-Task-State-Segments.md) |
| **process** | One `src/process.go:Process`: address space, descriptor table, exit code and signal state. It has exactly one kernel thread as its host. | [8.2 Process Lifecycle](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| **PID, PPID** | Process number and parent's number. PIDs count up from 1. The boot shell has PID 0. | [8.2 Process Lifecycle](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| **boot shell** | The `sh.elf` that `src/elf.go:elfLoad` starts at boot. It has no parent, stays on the BSP and uses the boot PML4. When it exits, the system halts. | [8.1 ELF Loading](8-Processes-and-System-Calls/8.1-ELF-Loading.md), [12.1 Shell](12-User-Programs/12.1-Shell.md) |
| **foreground process** | The process that may read the keyboard (`foregroundProc`). A parent hands the role to a child while it waits for it; for every other process, standard input reads as end of file. | [8.2 Process Lifecycle](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md), [9.4 Keyboard Input](9-Files-Pipes-and-Console-I-O/9.4-Keyboard-Input.md) |
| **background job** | A command started with `&`. The shell keeps up to 16 and collects finished ones before each prompt. | [12.1 Shell](12-User-Programs/12.1-Shell.md) |
| **WNOHANG** | The only option of `sys_waitpid`, and a required one: return at once if the child is still running. | [8.4 System Call Reference](8-Processes-and-System-Calls/8.4-System-Call-Reference.md) |
| **reap** | To collect the exit code of a finished child and remove it from the PID table. | [8.2 Process Lifecycle](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| **ELF, PT_LOAD** | The program file format and the type of segment that is copied into memory. The loader accepts only 64-bit little-endian x86-64 executables (ELFCLASS64, ELFDATA2LSB). | [8.1 ELF Loading](8-Processes-and-System-Calls/8.1-ELF-Loading.md) |
| **ABI** | Here, the register convention of a system call: number in RAX, arguments in RDI, RSI, RDX, R10, R8, result in RAX. | [8.3 System Call Entry and Dispatch](8-Processes-and-System-Calls/8.3-System-Call-Entry-and-Dispatch.md) |
| **SyscallFrame** | The saved registers of an interrupted context, laid out as `src/isr.S` pushes them. Despite its name it describes the frame of every interrupt, and writing to it changes what the program sees on return. | [8.3 System Call Entry and Dispatch](8-Processes-and-System-Calls/8.3-System-Call-Entry-and-Dispatch.md) |
| **SIGALRM, sigFrame** | The one signal gooos knows, used to preempt goroutines inside a user program, and the 104-byte record pushed on the user stack for it. | [8.5 User Signals and User Preemption](8-Processes-and-System-Calls/8.5-User-Signals-and-User-Preemption.md) |
| **sbrk, heap break** | Growing a process's heap, and the current end of it. The ceiling is 2 MiB above the end of the program image. | [7.3 Heap and Conservative GC](7-Memory-Management/7.3-Heap-and-Conservative-GC.md), [8.4 System Call Reference](8-Processes-and-System-Calls/8.4-System-Call-Reference.md) |
| **argument page** | The user page at 0x40300000 where `elfSpawn` puts the argument string. | [8.2 Process Lifecycle](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| **SDK** | The package `user/gooos`, which wraps the system calls for user programs. | [11.2 The gooos SDK Package](11-Userspace-Runtime-and-SDK/11.2-The-gooos-SDK-Package.md) |
| **rt0** | `user/rt0.S`: the entry point of every user program and the raw system call stubs. | [11.1 Program Startup and Runtime Hooks](11-Userspace-Runtime-and-SDK/11.1-Program-Startup-and-Runtime-Hooks.md) |

## Files, pipes and console

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **FS** | The in-memory file system `src/fs.go:FileSystem`: a flat table of 32 files, 256 KiB each, lost at reboot. | [9.1 In-Memory File System](9-Files-Pipes-and-Console-I-O/9.1-In-Memory-File-System.md) |
| **fsTask** | The service thread that carries out requests from `fsReqQ` one at a time. Program loading and the `sys_fs_*` calls go through it; reads and writes on file descriptors call the same functions directly. | [9.1 In-Memory File System](9-Files-Pipes-and-Console-I-O/9.1-In-Memory-File-System.md), [6.4 KEvent and Request Queues](6-Kernel-Threads/6.4-KEvent-and-Request-Queues.md) |
| **fd, descriptor table** | A small number that indexes the 16 `fds` entries of a process. Each entry is a `src/fd.go:FileDesc`: console, file, pipe end or socket. | [9.2 File Descriptors](9-Files-Pipes-and-Console-I-O/9.2-File-Descriptors.md) |
| **pipe end** | `pipeReader` or `pipeWriter`, two views of one 4096-byte buffer. Each counts its holders; the last writer to close produces end of file. | [9.3 Pipes](9-Files-Pipes-and-Console-I-O/9.3-Pipes.md) |
| **EOF, EPIPE** | End of file (`fdErrEOF`) and "writing to a pipe with no reader" (`fdErrPipe`). They reach user space as small negative numbers. | [9.2 File Descriptors](9-Files-Pipes-and-Console-I-O/9.2-File-Descriptors.md), [9.3 Pipes](9-Files-Pipes-and-Console-I-O/9.3-Pipes.md) |
| **scancode** | The number the keyboard sends for a key press or release, turned into ASCII by a table. | [9.4 Keyboard Input](9-Files-Pipes-and-Console-I-O/9.4-Keyboard-Input.md) |
| **keyboard ring** | A 64-entry buffer between the interrupt handler and the reader, with one producer and one consumer. A full ring drops the key. | [9.4 Keyboard Input](9-Files-Pipes-and-Console-I-O/9.4-Keyboard-Input.md) |
| **VGA, COM1, UART** | The 80 x 25 text screen at 0xB8000 and the first serial port. Standard output goes to both, standard error only to serial. | [9.5 VGA and Serial Output](9-Files-Pipes-and-Console-I-O/9.5-VGA-and-Serial-Output.md) |

## Networking

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **NIC, e1000** | The network card gooos drives, the Intel 82540EM that QEMU emulates. | [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md) |
| **PCI, BAR0** | The bus on which the card is found, and the register that holds the address of its MMIO area. | [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md) |
| **descriptor ring** | The table of buffers shared with the card by DMA: 64 entries to receive, 32 to send. Not related to file descriptors. | [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md) |
| **e1000 register names** | RCTL and TCTL control receiving and sending; RDT and TDT are the ring positions the driver writes; IMS enables interrupts; RAL0 and RAH0 hold the MAC address; RXT0 is the receive interrupt cause. | [10.1 PCI Discovery and the e1000 Driver](10-Networking/10.1-PCI-Discovery-and-the-e1000-Driver.md) |
| **netRxLoop** | The service thread that polls the receive ring and hands every frame to `src/net.go:ethernetDispatch`. | [10.2 Network Services and RX Dispatch](10-Networking/10.2-Network-Services-and-RX-Dispatch.md) |
| **netBuf pool** | 128 packet buffers in `src/netbuf.go`. Only the boot self-test allocates from it; live frames stay in the ring buffers. | [10.3 Packet Buffers, Helpers and Statistics](10-Networking/10.3-Packet-Buffers-Helpers-and-Statistics.md) |
| **netDiag** | The periodic dump of network state and counters to serial. | [10.3 Packet Buffers, Helpers and Statistics](10-Networking/10.3-Packet-Buffers-Helpers-and-Statistics.md) |
| **MAC, FCS, MTU** | Ethernet address, frame checksum, and the 1500-byte limit for an IP packet. | [10.4 Ethernet and ARP](10-Networking/10.4-Ethernet-and-ARP.md), [10.5 IPv4 and ICMP](10-Networking/10.5-IPv4-and-ICMP.md) |
| **ARP** and **SHA, SPA, THA, TPA** | The protocol that maps an IP address to a MAC address, and its fields: sender and target, hardware and protocol address. SHA is not a hash here. | [10.4 Ethernet and ARP](10-Networking/10.4-Ethernet-and-ARP.md) |
| **IHL, TOS, TTL** | IPv4 header fields: header length, service type, remaining hops (64 when sending). | [10.5 IPv4 and ICMP](10-Networking/10.5-IPv4-and-ICMP.md) |
| **ICMP** | Used for ping: gooos answers echo requests. | [10.5 IPv4 and ICMP](10-Networking/10.5-IPv4-and-ICMP.md) |
| **UDP binding** | A port with its datagram queue. A datagram for a full queue is dropped. | [10.6 UDP](10-Networking/10.6-UDP.md) |
| **DHCP, BOOTP, XID** | Address configuration, done by the user program `dhcp`; the packet format it inherits; and the number that matches a reply to its request. | [12.5 Network Programs](12-User-Programs/12.5-Network-Programs.md) |
| **DNS** | Only a stored server address. Nothing resolves names; `wget` accepts IP addresses only. | [10.8 Socket System Calls](10-Networking/10.8-Socket-System-Calls.md), [12.5 Network Programs](12-User-Programs/12.5-Network-Programs.md) |
| **socketFd** | The descriptor type behind a socket, for UDP and for the three TCP roles: idle, listener, connection. | [10.8 Socket System Calls](10-Networking/10.8-Socket-System-Calls.md) |
| **TCB** | The record of one TCP connection. The table has 16. | [10.7.1 TCP Connections and State Machine](10-Networking/10.7-TCP/10.7.1-TCP-Connections-and-State-Machine.md) |
| **LISTEN, SYN, ESTABLISHED, TIME_WAIT** | Connection states, and the flag that opens a connection. | [10.7.1 TCP Connections and State Machine](10-Networking/10.7-TCP/10.7.1-TCP-Connections-and-State-Machine.md) |
| **ISN** | The first sequence number of a connection, computed from `pitTicks`. | [10.7.1 TCP Connections and State Machine](10-Networking/10.7-TCP/10.7.1-TCP-Connections-and-State-Machine.md) |
| **ACK, FIN, PSH, RST, URG** | The other TCP flags: acknowledge, close, deliver now, abort, urgent. | [10.7.2 TCP Segments and Checksums](10-Networking/10.7-TCP/10.7.2-TCP-Segments-and-Checksums.md) |
| **MSS** | Largest TCP payload per segment, negotiated in the handshake; 536 if the peer names none. | [10.7.2 TCP Segments and Checksums](10-Networking/10.7-TCP/10.7.2-TCP-Segments-and-Checksums.md) |
| **RTO, RTT, SRTT, RTTVAR** | Retransmission timeout, and the round-trip time with its smoothed mean and variation, from which the timeout is computed. | [10.7.3 TCP Retransmission and RTT Estimation](10-Networking/10.7-TCP/10.7.3-TCP-Retransmission-and-RTT-Estimation.md) |
| **RTO scanner** | The single thread `tcpRTOScanner`, which checks all TCP timers every 5 ticks. | [10.7.3 TCP Retransmission and RTT Estimation](10-Networking/10.7-TCP/10.7.3-TCP-Retransmission-and-RTT-Estimation.md) |
| **SWS, persist timer** | Silly window syndrome, avoided by not announcing tiny windows; and the timer that probes a peer whose window is zero. | [10.7.4 TCP Flow Control](10-Networking/10.7-TCP/10.7.4-TCP-Flow-Control.md) |
| **cwnd, ssthresh** | Congestion window, and the threshold between fast and slow growth. | [10.7.5 TCP Congestion Control](10-Networking/10.7-TCP/10.7.5-TCP-Congestion-Control.md) |

## Build, tests and probes

| Term | Meaning in gooos | Explained in |
|---|---|---|
| **TINYGOROOT**, **runtime patch** | The private copy of TinyGo 0.40.1 that the build uses, and `scripts/tinygo_runtime.patch`, which adapts it to gooos. | [2.2 TinyGo Runtime Patch](2-Build-System-and-Toolchain/2.2-TinyGo-Runtime-Patch.md) |
| **target file** | `src/target.json` and `user/target.json`, the TinyGo settings for kernel and user programs. | [2.1 Makefile Targets and Kernel Linking](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md), [2.3 User Program Build and ELF Embedding](2-Build-System-and-Toolchain/2.3-User-Program-Build-and-ELF-Embedding.md) |
| **ELF embedding** | Turning the user programs into byte arrays in `src/user_binaries.go`, which the kernel copies into its file system at boot. | [2.3 User Program Build and ELF Embedding](2-Build-System-and-Toolchain/2.3-User-Program-Build-and-ELF-Embedding.md) |
| **ISR lint** | `scripts/lint_isr.go`, which rejects allocation and channel use in code that interrupt handlers call. | [2.4 Build-Time Safety Checks](2-Build-System-and-Toolchain/2.4-Build-Time-Safety-Checks.md) |
| **ISO** | `tmp/kernel.iso`, the bootable image; not the standards body. | [2.1 Makefile Targets and Kernel Linking](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md) |
| **feature flag** | A Go constant in `src/preempt_config.go`. Changing one means rebuilding. | [2.6 Compile-Time Feature Flags](2-Build-System-and-Toolchain/2.6-Compile-Time-Feature-Flags.md) |
| **probe** | Test code behind a `run*` flag in the kernel, or a user program made to exercise one mechanism (`goprobe`, `smpprobe`, `fdprobe`). | [2.6 Compile-Time Feature Flags](2-Build-System-and-Toolchain/2.6-Compile-Time-Feature-Flags.md), [12.6 Concurrency and Scheduling Probes](12-User-Programs/12.6-Concurrency-and-Scheduling-Probes.md) |
| **harness** | A script `scripts/test_*.sh` that builds, boots QEMU and searches the serial log for expected lines. | [13.1 Harness Conventions and the Release Gate](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md) |
| **flag flip** | How a harness enables a probe: edit `src/preempt_config.go` with `sed`, build, run, restore the file. | [13.1 Harness Conventions and the Release Gate](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md) |
| **marker** | A fixed line on serial that a harness looks for. Many start with `MARKER:`. | [13.1 Harness Conventions and the Release Gate](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md) |
| **autorun** | A test mode of the boot shell. With a matching probe flag set, the kernel writes `.autorun.sh` and starts `sh` with `--autorun`; the shell runs the lines, empties the file and then shows its prompt. Off in the committed build. | [12.1 Shell](12-User-Programs/12.1-Shell.md), [13.1 Harness Conventions and the Release Gate](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md) |
| **QEMU** | The emulator in which the Makefile targets and the harnesses run gooos. | [2.1 Makefile Targets and Kernel Linking](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md) |
| **HMP**, **sendkey** | QEMU's text monitor, and its command to press a key. Harnesses use it to type into the shell. | [13.3 Shell and Keyboard Harnesses](13-QEMU-Test-Harnesses/13.3-Shell-and-Keyboard-Harnesses.md) |
| **release gate** | `scripts/test_smp_release_gate.sh`: runs eight harnesses repeatedly and requires a pass rate, 95 % by default. | [13.1 Harness Conventions and the Release Gate](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md) |
| **AST** | Syntax tree: the form in which `tinyc` keeps and executes a program. | [12.3 Tiny C Interpreter](12-User-Programs/12.3-Tiny-C-Interpreter.md) |
| **smoke test** | The optional boot test of thread switching in `src/kthread_smoke.go`. | [6.3 Per-CPU Scheduler](6-Kernel-Threads/6.3-Per-CPU-Scheduler.md) |
| **stack audit** | Optional report of stack use in `src/stack_audit.go`. It inspects TinyGo tasks, so it does not cover kthreads. | [3.4 Boot Self-Tests and Stack Audit](3-Boot-and-Kernel-Initialization/3.4-Boot-Self-Tests-and-Stack-Audit.md) |
| **Ralph** | The script `scripts/ralph/ralph.sh`, which runs a coding agent in a loop. Not part of the operating system. | [14 Ralph Agent Loop](14-Ralph-Agent-Loop.md) |

## Labels in comments

Source comments refer to stages of the project's history. They are not names in the code, and the wiki avoids them.

| Label | What the comments use it for |
|---|---|
| **Route C** | Replacing goroutines in the kernel by kthreads. This is the design that runs now. |
| **M0** to **M7** | Steps of that change. M0 is the first thread switch, M5 the switch to `scheduler: none`, M6 the uniprocessor kernel, M7 user processes on APs. Some comments, for instance in `src/isr.S` and in `src/smp.go:apEntry`, count milestones of an older SMP plan with the same letters. |
| **legacy goroutine path** | Branches taken when `kschedRunning[cpu]` is nil. They remain for boot code and for reverting. |

## Where GLOSSARY.md and the code differ

These entries of `GLOSSARY.md` describe something other than the committed code. The right-hand column is what the code does.

| Entry | `GLOSSARY.md` says | The code |
|---|---|---|
| SMP, IPI | APs are discovered and halted; run queues per CPU and wake-up IPIs are planned. | APs run user processes from per-CPU queues, and `src/ipi.go:gooosWakeupCPU` wakes them. |
| FIFO | The kernel run queue holds goroutine-based tasks. | It holds kthreads. |
| SPSC, IPC | Channels are backed by single-producer, single-consumer rings. | The keyboard ring has that form, but it is not an IPC channel. Pipes use a Go channel, `src/pipe.go:pipe`. |
| CAS | Compare-and-swap protects run queues and spinlocks. | `src/stubs.S:spinlockAcquire` uses `xchg`, and the run queues are guarded by such spinlocks. |
| CR3 | Switched on every change between user and kernel. | Written when a Ring-3 host is resumed and in `processExit`. System calls run on the caller's page tables. |
| EFER, NXE | Boot sets LME and NXE. | Only LME is set, so pages are not marked non-executable. |
| FSBASE | Used for goroutine-local storage. | Not used. The kernel sets the GS base for per-CPU data. |
| PIC, IRQ | The PIC is masked in favour of the APIC. | `src/pic.go:picRemap` leaves all lines open, and the PIC stays the live route. |
| GC | User programs can use `gc=conservative` or `gc=leaking`. | Both target files say `conservative`. |
| TLB | Changes to page tables trigger a shootdown by IPI. | No such IPI exists. |
| OOM | The kernel panics. | `src/vm.go:allocPage` has no upper limit check. A process that exceeds its own heap limit gets -1 from `sys_sbrk`. |
| DMA | Future work. | The e1000 driver uses it for its rings. |
| KVM | gooos typically runs with KVM. | No Makefile target or script passes a KVM option to QEMU. |

`GLOSSARY.md` also lists abbreviations that occur nowhere in the kernel, user or script sources, such as ASLR, ATA, CFS, EDF, SMAP, SMEP and VLAN. They are left out here.

## Key files

| File | Role |
|---|---|
| `GLOSSARY.md` | The project's own alphabetical list of abbreviations. |
| `src/kthread.go:KernelThread` | Defines what a kernel thread is, with the states in `KState`. |
| `src/kthread_sched.go:kschedQueues` | Service tier; `kschedQueuesRing3` in the same file is the Ring-3 tier. |
| `src/kthread_ring3.go:ring3WrapperKT` | Body of a Ring-3 host. |
| `src/preempt_config.go:uniprocessorKernel` | Feature flags behind "uniprocessor kernel", "autorun" and "probe". |
| `src/process.go:Process` | Defines what a process is. |

Sources:

- `GLOSSARY.md`
- `src/kthread.go`
- `src/kthread_pool.go`
- `src/kthread_sched.go`
- `src/kthread_ring3.go`
- `src/kthread_event.go`
- `src/kthread_queue.go`
- `src/preempt_config.go`
- `src/smp.go`
- `src/process.go`
- `src/fs.go`
- `user/cmd/sh/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
