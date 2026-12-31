# Userspace Runtime and SDK

<details>
<summary>Relevant source files</summary>

- [`user/rt0.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/rt0.S)
- [`user/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/target.json)
- [`user/linker_user.ld`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/linker_user.ld)
- [`user/task_stack_amd64.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/task_stack_amd64.S)
- [`user/gooos/syscall.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/syscall.go)
- [`user/gooos/runtime_hooks.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/runtime_hooks.go)
- [`user/gooos/proc.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/proc.go)
- [`user/gooos/io.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/io.go)
- [`user/gooos/net.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/net.go)
- [`user/gooos/ps.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/ps.go)
- [`scripts/tinygo_runtime.patch`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/tinygo_runtime.patch)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)

</details>

A gooos program is ordinary Go code compiled by TinyGo. This section covers what stands between that code and the kernel: a small amount of assembly that starts the program and issues system calls, a patched TinyGo runtime that schedules goroutines inside the process, and the package `user/gooos`, which every program under `user/cmd` imports. All of it is linked into each program's own ELF file and runs in Ring 3. There is no shared library and no separate runtime process.

Control enters at `user/rt0.S:_start`, where the kernel jumps after loading the ELF. It leaves in one deliberate way only: `int $0x80`, issued by a stub in `user/rt0.S`. The SDK reaches those stubs when the program asks for something. The runtime reaches the same stubs on its own account when it has to sleep, write a byte or exit. Data crosses the boundary in registers, or through pointers into the program's memory that the kernel handler reads and writes directly.

## Components

- [11.1 Program Startup and Runtime Hooks](11-Userspace-Runtime-and-SDK/11.1-Program-Startup-and-Runtime-Hooks.md): from `_start` through the TinyGo runtime to `main.main` and back to `sys_exit`. Covers the memory layout, goroutine switching, the 1 MiB heap, the runtime's clock, and the two hooks in `user/gooos/runtime_hooks.go`.
- [11.2 The gooos SDK Package](11-Userspace-Runtime-and-SDK/11.2-The-gooos-SDK-Package.md): the functions a program calls for files, processes, sockets, console and signals. Lists results, limits and error values, and explains how a call becomes a system call.

The two pages share two files. `user/rt0.S` holds the entry point (11.1) and the system call stubs (both). The package `user/gooos` holds the public functions (11.2) and `runtime_hooks.go`, which only the runtime calls (11.1).

## Subsystem diagram

```mermaid
flowchart TD
  LD["src/process.go elfSpawn, src/elf.go elfLoad"] --> KT["src/kthread_ring3.go ring3WrapperKT"]
  KT -->|"jumpToRing3, iretq"| ST["user/rt0.S _start"]
  subgraph ELF["one user ELF, Ring 3"]
    ST -->|"call main"| RT["runtime main, run() (runtime_gooos_user.go in scripts/tinygo_runtime.patch)"]
    RT -->|"resume or pause a goroutine"| TS["user/task_stack_amd64.S tinygo_swapTask"]
    TS --> APP["user/cmd/*/main.go"]
    APP -->|"gooos.Println, gooos.Spawn, ..."| SDK["user/gooos: io.go, fs.go, proc.go, net.go, ps.go, signal.go"]
    RT -->|"gooosOnResume, gooosStackOverflow"| HK["user/gooos/runtime_hooks.go"]
    SDK --> SY["user/rt0.S syscall0 to syscall5"]
    HK --> SY
    RT -->|"sleepTicks, putchar, exit"| SY
  end
  SY -->|"int $0x80"| IS["src/isr.S isr_common"]
  IS --> GI["src/interrupt.go go_interrupt_handler"]
  GI --> SD["src/userspace.go syscallDispatch"]
  SD --> HD["file, pipe, process, socket and console handlers"]
```

The kernel boxes belong to other sections: loading and dispatch to [8 Processes and System Calls](8-Processes-and-System-Calls.md), the hosting thread to [6 Kernel Threads](6-Kernel-Threads.md), and the handlers' back ends to [9 Files, Pipes and Console I/O](9-Files-Pipes-and-Console-I-O.md) and [10 Networking](10-Networking.md). How the ELF is compiled, linked and embedded in the kernel is part of [2 Build System and Toolchain](2-Build-System-and-Toolchain.md).

## Data flow

The smallest program, `user/cmd/hello/main.go:main`, makes a single SDK call and returns. It still passes through every layer:

```mermaid
sequenceDiagram
  participant K as "kernel"
  participant S as "rt0.S"
  participant R as "TinyGo runtime"
  participant M as "hello main.main"
  participant G as "gooos.Println"
  K->>S: iretq to _start
  S->>R: call main
  R->>M: resume the main goroutine
  M->>G: Println("Hello, ...")
  G->>S: Print: syscall3(1, 1, ptr, len)
  S->>K: int $0x80
  K-->>S: RAX = bytes written
  S-->>G: uintptr, dropped by Print
  Note over G,K: a second sys_write sends the newline
  G-->>M: return
  M-->>R: main goroutine ends
  R->>S: exit(0): syscall1(0, 0)
  S->>K: int $0x80, sys_exit
```

1. **Start.** `src/kthread_ring3.go:ring3WrapperKT` calls `src/userspace.go:jumpToRing3` with the ELF entry point and the initial stack pointer. No arguments are passed; a program that wants them calls `user/gooos/proc.go:Args`.
2. **Runtime.** `_start` calls the symbol `main`. That is not the program's own function but one exported by the runtime file that `scripts/tinygo_runtime.patch` adds. It runs `run()`, which sets up the heap and starts the scheduler with one goroutine for `main.main`.
3. **SDK call.** `user/gooos/io.go:Println` calls `user/gooos/io.go:Print` twice, for the text and for the newline. `Print` passes the descriptor, the address and the length to `user/gooos/syscall.go:syscall3`.
4. **Trap.** `user/rt0.S:syscall3` moves the number from RDI to RAX, shifts each argument one register along and executes `int $0x80`.
5. **Kernel.** `src/interrupt.go:go_interrupt_handler` recognises vector 0x80 and hands the saved registers to `src/userspace.go:syscallDispatch`. `src/userspace.go:sysWriteHandler` finds the descriptor in the process's table and stores the result in the saved RAX.
6. **Return.** The stub returns RAX unchanged. Each SDK function decides what it means: many turn a negative value into an error, `Print` ignores it.
7. **End.** When `main.main` returns, the scheduler loop ends and the runtime issues `sys_exit` with code 0. `user/gooos/proc.go:Exit` does the same earlier, with a code of the program's choice.

## Shared data types

The layers exchange machine words, so the shared vocabulary is mostly a set of conventions. Three Go structs have a fixed layout that both sides depend on.

### The raw call: `user/gooos/syscall.go:syscall3`

```go
//go:linkname syscall3 syscall3
func syscall3(nr, a1, a2, a3 uintptr) uintptr
```

`syscall0` to `syscall5` follow this pattern and differ only in the number of arguments. The first word is the system call number. The numbers are written by hand in the SDK and again in `src/userspace.go`, with nothing that compares the two lists at build time. The file begins its list like this:

```go
	sysExit     = 0
	sysWrite    = 1 // (fd, buf, len) since 1c — sys_write fd repurposed POSIX
	sysRead     = 2 // (fd, buf, max) since 1c — added fd first arg
	sysExec     = 3
```

### What the kernel sees: `src/userspace.go:SyscallFrame`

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

This is the other end of the stub. `RAX` carries the number in and the result out. The arguments a1 to a5 arrive in `RDI`, `RSI`, `RDX`, `R10` and `R8`. The remaining fields are the interrupted program's state, which goes back into the registers on return.

### Records the kernel fills in

`user/gooos/net.go:UDPInfo` describes the sender of a datagram or the peer of an accepted connection:

```go
type UDPInfo struct {
	SrcIP   uint32
	SrcPort uint16
	_pad    uint16
}
```

`user/gooos/ps.go:ProcInfo` is one row of the process list:

```go
type ProcInfo struct {
	PID       uint32
	PPID      uint32
	State     uint8
	_pad1     [3]byte
	LastCpuID uint32
	Ticks     uint64
	StartTick uint64
	Name      [32]byte
}
```

A program passes the address of such a value and the kernel writes through it, so field order, padding and size (8 and 64 bytes) are part of the interface. The `_pad` fields are there to make the layout explicit. [11.2](11-Userspace-Runtime-and-SDK/11.2-The-gooos-SDK-Package.md) explains the fields.

## Key design decisions

**Goroutines exist here and not in the kernel.** The same compiler is used for both, with different settings. These lines of `user/target.json` define the user side:

```json
  "build-tags": ["gooos", "baremetal"],
  "goos": "linux",
  "goarch": "amd64",
  "gc": "conservative",
  "scheduler": "tasks",
```

`src/target.json` says `"scheduler": "none"` instead. The user files in the patch are guarded by `!kernelspace`, a build tag that only the kernel target sets.

**One process is one kernel thread.** All goroutines of a program run on the thread that hosts the process, and they switch cooperatively inside `user/task_stack_amd64.S:tinygo_swapTask`, which the kernel never sees. Two consequences follow:

- A program cannot use several CPUs by starting goroutines. It has to start more processes.
- A system call that waits, such as `user/gooos/proc.go:Sleep` or `user/gooos/proc.go:Wait`, stops every goroutine of the program. `time.Sleep` parks only the caller, because it goes through the runtime's own sleep queue.

**`Yield` is not `runtime.Gosched`.** `user/gooos/proc.go:Yield` offers the CPU to another kernel thread. `runtime.Gosched` passes control to another goroutine of the same program. A goroutine that never gives way can be interrupted only with a signal handler, see [8.5 User Signals and User Preemption](8-Processes-and-System-Calls/8.5-User-Signals-and-User-Preemption.md).

**The SDK package is not optional.** The patched runtime declares `gooosOnResume` and `gooosStackOverflow` without a body, and `user/gooos/runtime_hooks.go` supplies them. The user body of `gooosOnResume` is empty. A program that does not import the package has no definition for either.

**Memory is small and fixed.** Each program has a heap of 1 MiB, reserved in `user/rt0.S` and bounded in `user/linker_user.ld`. It does not grow. Goroutine stacks of 8 KiB each come out of it, and so does the 128 KiB buffer of every `ReadFile` call.

**The SDK is thin.** Apart from `TCPSendAll`, no function repeats a system call to finish or retry a transfer. Transfer limits of the kernel, such as 4096 bytes for one `Write`, are therefore visible to the program.

### Know before relying on it

Both points were read from the code and not reproduced by running it.

- The linker script's `_stack_top` lies below the stack pointer a program starts with, so a garbage collection that starts while a goroutine runs would scan beyond the mapped stack; [11.1](11-Userspace-Runtime-and-SDK/11.1-Program-Startup-and-Runtime-Hooks.md) gives the details.
- Messages printed by the runtime itself, such as a panic text or the stack overflow notice, are lost because they use an outdated argument order for `sys_write`; the program then ends with code 1 and no explanation ([11.1](11-Userspace-Runtime-and-SDK/11.1-Program-Startup-and-Runtime-Hooks.md)).

## See also

- [12 User Programs](12-User-Programs.md) for the shell, editor, network tools and probes built on this layer.
- [8.4 System Call Reference](8-Processes-and-System-Calls/8.4-System-Call-Reference.md) for the kernel's side of every number.
- [2.2 TinyGo Runtime Patch](2-Build-System-and-Toolchain/2.2-TinyGo-Runtime-Patch.md) for the whole patch, including the kernel part.

Sources:

- `user/rt0.S`
- `user/target.json`
- `user/linker_user.ld`
- `user/task_stack_amd64.S`
- `user/gooos/syscall.go`
- `user/gooos/runtime_hooks.go`
- `user/gooos/proc.go`
- `user/gooos/io.go`
- `user/gooos/net.go`
- `user/gooos/ps.go`
- `scripts/tinygo_runtime.patch`
- `src/userspace.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
