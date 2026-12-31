# Processes and System Calls

<details>
<summary>Relevant source files</summary>

- [`src/elf.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/elf.go)
- [`src/process.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/process.go)
- [`src/user_signal.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/user_signal.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`src/kthread_ring3.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_ring3.go)
- [`src/interrupt.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/interrupt.go)
- [`src/lapic_timer.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/lapic_timer.go)

</details>

This section covers the boundary between the gooos kernel and the programs it runs. A process is one Ring 3 program with a `src/process.go:Process` record, a descriptor table and one kernel thread that hosts it. Every process except the boot shell also has its own page tables and a PID. Programs start from ELF files in the in-memory file system, ask the kernel for services with `int $0x80`, and end in `src/process.go:processExit`.

Control enters the subsystem in three places. At the end of boot, `src/userspace.go:setupUserspace` loads `sh.elf`. After that, vector 0x80 brings every system call to `src/userspace.go:syscallDispatch`, and the timer on the boot CPU (BSP) can redirect a running program into its SIGALRM handler. Control leaves through `src/stubs.S:jumpToRing3` on the first entry to a program and through the `iretq` in `src/isr.S:isr_common` on every later return. Handlers pass the actual work on to other subsystems: files, console, network and the kernel-thread scheduler.

## Components

- [8.1 ELF Loading](8-Processes-and-System-Calls/8.1-ELF-Loading.md): `src/elf.go:elfParse` validates an ELF64 executable. `src/elf.go:elfLoad` maps the boot shell into the boot address space, and `src/process.go:elfSpawn` maps every other program into page tables of its own.
- [8.2 Process Lifecycle](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md): the `Process` record from creation to reaping, including PID allocation, descriptor inheritance, CPU placement, exit, wait and keyboard ownership.
- [8.3 System Call Entry and Dispatch](8-Processes-and-System-Calls/8.3-System-Call-Entry-and-Dispatch.md): the trap path from the stub in `user/rt0.S` to a handler and back, the register convention, blocking inside a call, and access to user memory.
- [8.4 System Call Reference](8-Processes-and-System-Calls/8.4-System-Call-Reference.md): all 39 calls, numbered 0 to 38, with arguments, results, limits and SDK wrappers.
- [8.5 User Signals and User Preemption](8-Processes-and-System-Calls/8.5-User-Signals-and-User-Preemption.md): the single signal, SIGALRM, which lets a program interrupt a goroutine of its own that never yields.

## Subsystem diagram

```mermaid
flowchart TD
    MAIN["src/main.go: main"] --> SU["src/userspace.go: setupUserspace"]
    SU --> EL["src/elf.go: elfLoad"]
    EL --> KR["src/kthread_ring3.go: ring3WrapperKT"]
    SP["src/process.go: elfSpawn"] --> KR
    FS["src/fs.go: fsTask"] -. "ELF bytes" .-> EL
    FS -. "ELF bytes" .-> SP
    KR -- "jumpToRing3, iretq" --> U["user/cmd programs in Ring 3"]
    U -- "int 0x80" --> ISR["src/isr.S: isr_common"]
    ISR --> GI["src/interrupt.go: go_interrupt_handler"]
    GI -- "vector 0x80" --> SD["src/userspace.go: syscallDispatch"]
    SD -- "exec, spawn" --> SP
    SD -- "exec, wait" --> PW["src/process.go: processWait"]
    SD -- "exit" --> PX["src/process.go: processExit"]
    PX -. "Exited, ExitCode" .-> PW
    SD -- "descriptors, whole files" --> FD["src/fd.go, src/fs.go"]
    SD -- "sockets" --> NET["src/netsock.go"]
    SD -- "sigaction, sigreturn" --> SIG["src/user_signal.go"]
    GI -- "vector 0xFE on the BSP" --> LT["src/lapic_timer.go: handleLAPICTimer"]
    LT -- "maybeDeliverSignal" --> SIG
```

Solid arrows are control flow and dotted arrows are data. The return path is not drawn: a handler writes its result into the saved register frame, and `isr_common` restores that frame with `iretq`. `src/user_signal.go` works on the same frame, which is how both signal delivery and `sys_sigreturn` change where the program continues.

## Data flow

The main path is a program that starts another one and waits for it, as the shell does for a foreground command.

```mermaid
sequenceDiagram
    participant P as "parent (Ring 3)"
    participant D as "syscallDispatch"
    participant S as "elfSpawn"
    participant T as "child's kernel thread"
    participant C as "child (Ring 3)"

    P->>D: int 0x80, RAX=3 (sys_exec)
    D->>S: sysExecHandler, elfExec
    S->>S: read and parse ELF, build Process and page tables
    S->>T: kschedSpawnRing3Wrapper(child)
    S-->>D: child
    D->>D: processWait: hand over keyboard, poll Exited
    T->>C: ring3WrapperKT, jumpToRing3
    C->>D: int 0x80 for each service, on the child's thread
    D-->>C: result in RAX
    C->>D: int 0x80, RAX=0 (sys_exit)
    D->>T: processExit: free pages, set Exited, kschedExit
    D-->>P: RAX = exit code
```

1. **Boot.** `src/main.go:main` calls `setupUserspace` as its last step. `elfLoad` reads `sh.elf`, maps it, queues its kernel thread on CPU 0 and then stays in a loop that dispatches kernel threads on that CPU. If the shell exits, the loop ends and CPU 0 halts.
2. **Trap.** The CPU switches to the kernel stack named by `TSS.RSP0`. `src/isr.S:isr_common` saves the registers, and `src/interrupt.go:go_interrupt_handler` passes the frame to `syscallDispatch`, which selects a handler by `frame.RAX`.
3. **Identify the caller.** A handler that needs the process calls `src/process.go:currentProc`. It reads the per-CPU `CurrentPoolIdx` and looks the process up in `src/ring3_pool.go:procByPoolSlot`.
4. **Load.** `src/userspace.go:sysExecHandler` copies the path and argument string into kernel buffers. `elfSpawn` obtains the file from the file system thread, checks it, creates page tables with `src/proc_pml4.go:newProcPML4`, registers a PID, inherits the parent's descriptors (sockets excepted) and fills the child's pages.
5. **Start.** `src/kthread_ring3.go:kschedSpawnRing3Wrapper` queues a kernel thread, on an application processor (AP) if one is online and otherwise on CPU 0. That thread runs `src/kthread_ring3.go:ring3WrapperKT`, which loads the child's page tables and kernel stack pointer and jumps to the ELF entry point.
6. **Wait.** `src/process.go:processWait` makes the child the foreground process, so that it receives the keyboard, and parks for one tick at a time until `proc.Exited` is set. `sys_spawn` skips this step and returns the PID. The parent can collect the code later with `sys_wait` or `sys_waitpid`.
7. **Exit.** `processExit` frees the recorded user pages, publishes `ExitCode` and `Exited`, returns to the boot page tables, closes the descriptors and ends the kernel thread with `src/kthread_lifecycle.go:kschedExit`. The waiting parent restores the previous foreground process and removes the PID entry.

A signal takes a shorter route. `src/lapic_timer.go:handleLAPICTimer` counts ticks for the process each CPU last ran. When a process with a registered handler reaches its quantum and the timer has interrupted it in Ring 3 on the BSP, `src/user_signal.go:maybeDeliverSignal` pushes a `sigFrame` on the user stack and points the saved `RIP` at the handler. `src/user_signal.go:sysSigreturnHandler` later copies the saved values back.

## Shared data types

### `src/process.go:Process`

The loader fills this record, the system call handlers consult it, and the exit code clears it.

```go
type Process struct {
	ExitCode    uintptr
	Exited      uint32
	ArgString   [256]byte
	ArgLen      int
	UserPages   [maxUserPages]uintptr
	UserPaddrs  [maxUserPages]uintptr
	UserPageCnt int
	HeapBreak   uintptr
	HeapLimit   uintptr // sys_sbrk ceiling; HeapBreak + userHeapLimit on init
	EntryPoint  uintptr
	StackTop    uintptr

	parent  *Process     // nil for the boot shell
	exitCh  chan uintptr // parent waits here; child sends exit code
	poolIdx int          // ring3StackPool slot index, -1 if none

	// ...
	fds [procMaxFDs]FileDesc
	// ...
	pml4 uintptr
	// ...
	pid uint32
	// ...
	LastCpuID uint32
	// ...
	SigAlrmHandler uintptr
	// ...
	UserPreemptPending uint32
	// ...
	UserQuantumTicks uint32
	// ...
	UserQuantumCounter uint32
	// ...
	SigInProgress uint32
	// ...
	SigSavedRSP uintptr
}
```

| Fields | Role | Page |
|---|---|---|
| `EntryPoint`, `StackTop`, `ArgString`, `HeapBreak`, `HeapLimit` | Starting state of the program; `sys_sbrk` later moves `HeapBreak` up to `HeapLimit` | [8.1](8-Processes-and-System-Calls/8.1-ELF-Loading.md) |
| `UserPages`, `UserPaddrs`, `UserPageCnt` | The user pages to free on exit, at most 512 | [8.1](8-Processes-and-System-Calls/8.1-ELF-Loading.md), [8.2](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| `ExitCode`, `Exited`, `parent`, `pid` | Exit protocol: the code is written before the flag, and only `parent` may collect it | [8.2](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| `poolIdx`, `pml4` | Slot of the hosting kernel thread, and the page-table root (0 for the boot shell, which uses the boot tables) | [8.2](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md) |
| `fds` | Open descriptors | [9 Files, Pipes and Console I/O](9-Files-Pipes-and-Console-I-O.md) |
| `SigAlrmHandler` to `SigSavedRSP` | SIGALRM registration, tick accounting and delivery state | [8.5](8-Processes-and-System-Calls/8.5-User-Signals-and-User-Preemption.md) |

Two fields are left over from an earlier design. `exitCh` is allocated but neither sent to nor received from in the running kernel, although its comment says otherwise. `LastCpuID` stays 0, because its only writer is in unused goroutine code.

### `src/userspace.go:SyscallFrame`

All handlers have the signature `func(frame *SyscallFrame)`. The struct is laid over the registers that the CPU and `src/isr.S` pushed on the kernel stack.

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

`RAX` holds the call number on entry and the result on return. Arguments are in `RDI`, `RSI`, `RDX`, `R10` and `R8`. Because the frame is the live saved state and not a copy, writing `RIP` and `RSP` moves the program, which the signal code relies on. The low two bits of `CS` tell the timer whether it interrupted user code.

### `src/elf.go:Elf64Phdr`

`elfParse` returns the loadable segments in this form to both loaders.

```go
type Elf64Phdr struct {
	Type   uint32
	Flags  uint32
	Offset uint64
	Vaddr  uintptr
	Paddr  uintptr
	Filesz uint64
	Memsz  uint64
	Align  uint64
}
```

The loaders map `Memsz` bytes at `Vaddr` and copy `Filesz` bytes from `Offset`. The rest stays zero. They ignore `Flags`, so every user page is writable. The slice points into one static buffer that the next `elfParse` call overwrites.

### `src/user_signal.go:sigFrame`

This is the 104-byte block that delivery writes to the user stack and `sys_sigreturn` reads back.

```go
type sigFrame struct {
	Magic  uint64
	R11    uint64
	R10    uint64
	R9     uint64
	R8     uint64
	RDI    uint64
	RSI    uint64
	RDX    uint64
	RCX    uint64
	RAX    uint64
	RFLAGS uint64
	RSP    uint64
	RIP    uint64
}
```

`Magic` must be `0xDEADBEEF` on return, or the process is ended. The struct documents the layout. The code writes and reads the thirteen words one by one.

## Key design decisions

- **One kernel thread per process.** A system call runs on the thread that hosts the caller, so a handler can block in the middle and resume later. After each switch back, `src/kthread_ring3.go:kthreadResumeRing3Ctx` reinstalls the page tables, `TSS.RSP0` and `CurrentPoolIdx`, because the thread may be on another CPU. See [6 Kernel Threads](6-Kernel-Threads.md).
- **Comments describe an older design.** The header of `src/process.go` and many function comments speak of goroutines that report their exit over a channel. The kernel is built with `scheduler: none`. `src/process.go:ring3Wrapper` has no live caller, and parents poll `Exited`.
- **Exec does not replace the caller.** `sys_exec` is `elfSpawn` followed by `processWait`. There is no fork and no call that ends another process.
- **The kernel is mapped in every address space.** The tables from `newProcPML4` share the kernel's first 1 GiB. A handler can thus use user pointers directly, and `elfSpawn` can fill a child's pages through their physical addresses without switching to its tables.
- **Placement depends on the CPU count.** The boot shell always runs on CPU 0. Other programs run on APs when there are any, and share CPU 0 with the shell when there are none. See [5 Multiprocessor Support](5-Multiprocessor-Support.md).
- **Call numbers exist twice.** They are constants in `src/userspace.go` and again in the `user/gooos` package. Nothing generates one from the other. See [11 Userspace Runtime and SDK](11-Userspace-Runtime-and-SDK.md).

Three findings matter to anyone who builds on this section. All were read from the code and not run.

- Most handlers do not check user pointers, and an unmapped one halts the CPU instead of ending the process ([8.3](8-Processes-and-System-Calls/8.3-System-Call-Entry-and-Dispatch.md)).
- A program that exits on an AP does not give back its slot among the 32 kernel threads, and no exit returns the child's lower-level page tables, so long sessions run out of resources ([8.2](8-Processes-and-System-Calls/8.2-Process-Lifecycle.md)).
- SIGALRM reaches only processes on the BSP, so with two or more CPUs a program started from the shell never receives it ([8.5](8-Processes-and-System-Calls/8.5-User-Signals-and-User-Preemption.md)).

Sources:

- `src/elf.go`
- `src/process.go`
- `src/user_signal.go`
- `src/userspace.go`
- `src/kthread_ring3.go`
- `src/interrupt.go`
- `src/lapic_timer.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
