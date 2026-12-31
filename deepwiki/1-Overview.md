# Overview

<details>
<summary>Relevant source files</summary>

- [`Makefile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/Makefile)
- [`user/Makefile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/Makefile)
- [`Dockerfile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/Dockerfile)
- [`grub/grub.cfg`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/grub/grub.cfg)
- [`src/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/target.json)
- [`user/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/target.json)
- [`src/preempt_config.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_config.go)
- [`src/boot.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/boot.S)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/process.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/process.go)
- [`src/kthread.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread.go)
- [`src/fd.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/fd.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`user/cmd/sh/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/main.go)

</details>

gooos is a small operating system for 64-bit x86 PCs, written in Go and assembly. The Go code is compiled with TinyGo and runs directly on the machine, with no other operating system underneath. It has its own kernel threads, page tables, processes with separate address spaces, an in-memory file system, a TCP/IP stack, support for several CPUs, and 22 user programs, among them a shell and an editor. The `Makefile` runs it in QEMU.

There are two kinds of code. The **kernel** (`src/`) runs in Ring 0, the CPU's privileged mode, and is one binary that contains all drivers and services. **User programs** (`user/`) run in Ring 3 and reach the kernel only through `int $0x80`. Control enters the system when GRUB jumps to `src/boot.S:_start`. After boot the kernel reacts to three things: system calls, interrupts, and work queued for its own threads. Input comes from the PS/2 keyboard and an optional Intel e1000 network card, and output goes to the VGA text screen, the serial port COM1 and the network. Nothing is written to a disk, so all files disappear at power-off.

## Source tree

This wiki covers the following paths of the repository and nothing else.

| Path | Contents |
|---|---|
| `src/` | The kernel: Go files of one package `main`, eight assembly files, `src/linker.ld` and `src/target.json`. `src/user_binaries.go` is generated and holds the user programs as byte arrays |
| `user/` | `user/cmd/` has one directory per program, `user/gooos/` is the library they all import. Startup code, linker script and TinyGo target are next to them |
| `scripts/` | The TinyGo runtime patch, build helpers and checks, 33 `test_*.sh` scripts, and the separate tool `scripts/ralph/` |
| `grub/` | `grub/grub.cfg`, a single menu entry that loads the kernel |
| `Makefile` | Builds the kernel and the ISO, starts QEMU |
| `Dockerfile` | A build environment without QEMU |
| `GLOSSARY.md` | Abbreviations used in the project |

## Components

- [2 Build System and Toolchain](2-Build-System-and-Toolchain.md): from source to `tmp/kernel.iso`, the patched TinyGo, build checks, compile-time flags.
- [3 Boot and Kernel Initialization](3-Boot-and-Kernel-Initialization.md): from the GRUB entry through long mode and `src/main.go:main` to the shell.
- [4 Interrupts, Timers and CPU Protection](4-Interrupts-Timers-and-CPU-Protection.md): the one entry path for exceptions, devices, timers and system calls.
- [5 Multiprocessor Support](5-Multiprocessor-Support.md): starting the other CPUs, per-CPU data, spinlocks, interrupts between CPUs.
- [6 Kernel Threads](6-Kernel-Threads.md): the scheduler, blocking and waking, and the threads that host processes.
- [7 Memory Management](7-Memory-Management.md): the page allocator, address spaces, the kernel heap and its garbage collector.
- [8 Processes and System Calls](8-Processes-and-System-Calls.md): loading ELF files, process life cycle, all 39 system calls, the one signal.
- [9 Files, Pipes and Console I/O](9-Files-Pipes-and-Console-I-O.md): file descriptors and what stands behind them.
- [10 Networking](10-Networking.md): the e1000 driver, ARP, IPv4, ICMP, UDP, TCP and the socket calls.
- [11 Userspace Runtime and SDK](11-Userspace-Runtime-and-SDK.md): what happens before a program's `main`, and the package `user/gooos`.
- [12 User Programs](12-User-Programs.md): the shell, editor, Tiny C interpreter, utilities, network tools and probes.
- [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md): the scripts that boot the system and search its serial output.
- [14 Ralph Agent Loop](14-Ralph-Agent-Loop.md): a helper that runs a coding agent repeatedly. It is not part of the operating system.
- [15 Glossary](15-Glossary.md): the terms used on these pages.

### Module map

The kernel has no sub-packages. The file names are the only grouping, and this table shows where to look first.

| To find out about | Open | Section |
|---|---|---|
| Boot order | `src/boot.S`, `src/main.go` | [3](3-Boot-and-Kernel-Initialization.md) |
| Interrupts, clocks, sleeping | `src/isr.S`, `src/interrupt.go`, `src/pit.go`, `src/lapic_timer.go`, `src/afterticks.go` | [4](4-Interrupts-Timers-and-CPU-Protection.md) |
| Several CPUs | `src/smp.go`, `src/trampoline.S`, `src/percpu.go`, `src/ipi.go`, `src/spinlock.go` | [5](5-Multiprocessor-Support.md) |
| Scheduling | `src/kthread_sched.go`, `src/kthread_lifecycle.go`, `src/kthread_switch.S` | [6](6-Kernel-Threads.md) |
| Pages and address spaces | `src/vm.go`, `src/proc_pml4.go` | [7](7-Memory-Management.md) |
| Processes and system calls | `src/process.go`, `src/elf.go`, `src/userspace.go` | [8](8-Processes-and-System-Calls.md) |
| Files, pipes, keyboard, screen | `src/fd.go`, `src/fs.go`, `src/pipe.go`, `src/keyboard.go`, `src/vga.go`, `src/serial.go` | [9](9-Files-Pipes-and-Console-I-O.md) |
| Network | `src/net.go`, `src/e1000.go`, `src/ipv4.go`, `src/udp.go`, `src/tcp.go`, `src/netsock.go` | [10](10-Networking.md) |
| The program side of a system call | `user/gooos/syscall.go`, `user/rt0.S` | [11](11-Userspace-Runtime-and-SDK.md) |

## Subsystem diagram

The running system. The numbers in the boxes are the sections of this wiki.

```mermaid
flowchart TD
    APP["12: user/cmd/*, sh and 21 more"] -->|"gooos.Print, gooos.Exec, ..."| SDK["11: user/gooos, user/rt0.S"]
    SDK -->|"int 0x80"| ISR["4: src/isr.S, src/interrupt.go"]
    DEV["src/keyboard.go, src/pit.go, src/lapic_timer.go"] -->|"interrupts"| ISR
    ISR -->|"vector 0x80"| SYS["8: src/userspace.go syscallDispatch"]
    ISR -->|"preempt request"| KT["6: src/kthread_sched.go"]
    SYS -->|"exec, spawn, wait, exit"| PROC["8: src/process.go"]
    SYS -->|"read, write, open"| FD["9: src/fd.go"]
    SYS -->|"sockets"| SOCK["10: src/netsock.go"]
    SYS -->|"sleep, yield"| KT
    PROC -->|"one host thread per process"| KT
    PROC -->|"address space"| VM["7: src/vm.go, src/proc_pml4.go"]
    PROC -->|"program image"| FS["9: src/fs.go, in memory"]
    FD --> FS
    FD --> CON["9: src/vga.go, src/serial.go, src/keyboard_irq.go"]
    SOCK --> NET["10: src/udp.go, src/tcp.go, src/ipv4.go"]
    NET --> NIC["10: src/e1000.go"]
    KT <-->|"other CPUs, wake-up"| SMP["5: src/smp.go, src/ipi.go"]
    KT -->|"iretq into Ring 3"| APP
```

## Data flow

### From GRUB to the shell prompt

```mermaid
sequenceDiagram
    participant G as "GRUB"
    participant B as "boot.S and runtime"
    participant M as "main, CPU 0"
    participant A as "other CPUs"
    participant S as "sh.elf, Ring 3"
    G->>B: load /boot/kernel.bin, jump to _start
    B->>B: page tables, 64-bit mode, heap
    B->>M: main()
    M->>M: interrupts, scheduler, memory
    M->>A: smpInit() starts them
    A->>A: own tables, then wait
    M->>M: network, service threads, files
    M->>S: setupUserspace(), elfLoad("sh.elf")
    S->>S: clear the screen, print the banner
    S->>M: ShellReady(), system call 38
    M->>A: bspBootDone = 1, start taking processes
    S->>S: print the prompt, read a line
```

1. **GRUB** boots the only entry in `grub/grub.cfg` without a delay and jumps to `src/boot.S:_start` in 32-bit mode.
2. **Assembly** maps the first 1 GiB of memory onto itself, switches to 64-bit mode and calls the patched TinyGo runtime, which sets up the heap and calls `src/main.go:main`.
3. **`main`** starts, in this order: serial port, interrupt tables, 100 Hz timer, keyboard, kernel-thread scheduler, page allocator, the other CPUs, the final segment tables, the per-CPU timer, and the network card if there is one. Small self-tests run in between and report on the serial port.
4. **Services and files.** `main` queues the file system thread `src/fs.go:fsTask` and the network threads. It then copies the 22 embedded programs and five text files into the in-memory file system.
5. **Shell.** `src/userspace.go:setupUserspace` calls `src/elf.go:elfLoad`, which maps `sh.elf` and queues a kernel thread for it. `main` never returns: `elfLoad` stays in a loop that runs the threads of CPU 0.
6. **Second stage.** `user/cmd/sh/main.go:main` prints its banner and calls `gooos.ShellReady()`. Only now does `src/main.go:bootActivatePostShellReady` release the other CPUs and allow preemption to begin. The prompt `$ ` follows.

[3 Boot and Kernel Initialization](3-Boot-and-Kernel-Initialization.md) covers each step.

### What a typed command does

The shell runs `help`, `echo`, `clear` and `exit` itself. For any other word `X` it asks the kernel to run the file `X.elf`:

1. `user/gooos/proc.go:Exec` issues `int $0x80`, and `src/userspace.go:syscallDispatch` selects the handler by number.
2. `src/process.go:elfSpawn` reads the program from the file system, builds an address space and copies the shell's open descriptors.
3. `src/kthread_ring3.go:kschedSpawnRing3Wrapper` queues a kernel thread for the new process, on another CPU if there is one and otherwise on CPU 0. That thread jumps to Ring 3.
4. The shell waits in `src/process.go:processWait` until the program calls `sys_exit`, then prints the next prompt.

## Building and running

The build needs GNU `as`, `ld.lld`, the GRUB tools and a TinyGo 0.40.1 tree that has been patched with `scripts/patch_tinygo_runtime.sh`. The `Makefile` looks for that tree at `$(HOME)/.local/tinygo0.40.1` unless `TINYGOROOT` says otherwise, and does not apply the patch itself. With these in place:

```sh
bash scripts/patch_tinygo_runtime.sh   # once per TinyGo tree
make iso                               # user programs, kernel, tmp/kernel.iso
make run                               # boot it in QEMU
```

| Target | What it does |
|---|---|
| `make build` | Builds user programs and kernel, runs the linter (which needs the host's `go`) and the globals check, but makes no ISO |
| `make iso` | Builds user programs, kernel and `tmp/kernel.iso`, without those two checks |
| `make run` | Boots the ISO, with the serial port on the terminal. No CPU count is passed to QEMU |
| `make run-smp` | The same with four CPUs |
| `make run-net` | The same as `run`, plus an e1000 card and forwarded ports. `make test-net` runs a scripted check of this setup |

Type into the QEMU window, not into the terminal: the kernel only sends to the serial port and never reads from it. After a change under `user/`, use `make iso` first, because the `run` targets do not rebuild user programs. The `Dockerfile` supplies everything except QEMU, but it builds a pinned commit and not your working tree. Details are in [2.1 Makefile Targets and Kernel Linking](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md) and [2.5 Docker Build Environment](2-Build-System-and-Toolchain/2.5-Docker-Build-Environment.md).

## Shared data types

Three types come up in nearly every section. The excerpts keep the fields that link them.

`src/process.go:Process` describes a user program that has been started:

```go
type Process struct {
	ExitCode    uintptr
	Exited      uint32
	// ...
	parent  *Process     // nil for the boot shell
	// ...
	poolIdx int          // ring3StackPool slot index, -1 if none
	// ...
	fds [procMaxFDs]FileDesc
	// ...
	pml4 uintptr
	// ...
}
```

`pml4` is the root of its page tables, or 0 for the boot shell, which uses the kernel's own. `fds` holds its 16 descriptor slots. `poolIdx` is the slot of the kernel thread that hosts it. The comment on that field names an older stack pool.

`src/kthread.go:KernelThread` is what the kernel schedules:

```go
type KernelThread struct {
	SavedRSP uintptr // offset 0:  parked RSP
	State    uint32  // offset 8:  KState
	OwnerCPU uint32  // offset 12: last / current CPU index
	// ...
	Stack KernelStack
	// ...
	Slot int32
	// ...
}
```

There are 32 of these in a fixed array, shared by kernel services and processes. While a thread is not running, `SavedRSP` points at its registers on its own stack. `Slot` leads from the thread to its process through `src/kthread_ring3.go:kthreadHostedProc`.

`src/fd.go:FileDesc` is what a descriptor refers to: the console, a file, a pipe end or a socket.

```go
type FileDesc interface {
	Read(buf []byte) (int, fdErr)
	Write(buf []byte) (int, fdErr)
	Close() fdErr
}
```

## Key design decisions

- **Goroutines exist only in user programs.** `src/target.json` sets `"scheduler": "none"` and `user/target.json` sets `"scheduler": "tasks"`. The kernel runs its own [kernel threads](6-Kernel-Threads.md).
- **Many comments describe an earlier kernel.** They speak of goroutines, channels or the TinyGo scheduler in kernel code, and the boot message "Scheduler: TinyGo goroutines active" does too. Trust the code. Unused remains of that design are still in `src/`, and these pages label them.
- **CPU 0 is special.** It runs all service threads and the shell. The other CPUs run only processes, including the system calls those processes make. `src/preempt_config.go:uniprocessorKernel` and `src/preempt_config.go:userspaceSMP` select this layout.
- **User programs are part of the kernel image.** There is no disk. A new program has to be added to `user/Makefile:CMDS` and to `src/main.go:main`.
- **Configuration happens at compile time.** The switches are constants in `src/preempt_config.go`, and all test probes are off in the committed tree. Threads, files, descriptors and connections live in arrays of constant length.

Three findings to know before you start. They were read from the code, not reproduced by running it:

- With more than one CPU, a program that exits does not give back its kernel-thread slot, so after about 30 commands at most the pool of 32 is empty and CPU 0, which runs the shell, halts ([6.1](6-Kernel-Threads/6.1-KernelThread-Types-and-Stack-Pool.md#slots-of-threads-that-exit-on-an-ap)).
- The kernel's spinlock does not exclude other CPUs after a CPU has had to wait for it, which affects all kernel data that it is meant to protect ([5.3](5-Multiprocessor-Support/5.3-Spinlocks-and-Lock-Ordering.md#contended-acquires-do-not-take-the-lock)).
- A page fault in a user program, for example an access to an unmapped address, halts the CPU instead of ending the program ([4.6](4-Interrupts-Timers-and-CPU-Protection/4.6-Fault-Handling-and-Panic-Output.md)).

## Where to read next

- **To run it and look around:** [2 Build System and Toolchain](2-Build-System-and-Toolchain.md), then [12.1 Shell](12-User-Programs/12.1-Shell.md).
- **To understand the kernel:** sections [3](3-Boot-and-Kernel-Initialization.md), [6](6-Kernel-Threads.md) and [8](8-Processes-and-System-Calls.md) in this order. Together they follow one program from boot to exit.
- **To write a user program:** `user/cmd/hello/main.go` as the smallest example, [11 Userspace Runtime and SDK](11-Userspace-Runtime-and-SDK.md), then [2.3 User Program Build and ELF Embedding](2-Build-System-and-Toolchain/2.3-User-Program-Build-and-ELF-Embedding.md).
- **To change the kernel:** [2.4 Build-Time Safety Checks](2-Build-System-and-Toolchain/2.4-Build-Time-Safety-Checks.md) and [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md).

Sources:

- `Makefile`
- `user/Makefile`
- `Dockerfile`
- `grub/grub.cfg`
- `src/target.json`
- `user/target.json`
- `src/preempt_config.go`
- `src/boot.S`
- `src/main.go`
- `src/process.go`
- `src/kthread.go`
- `src/fd.go`
- `src/userspace.go`
- `user/cmd/sh/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
