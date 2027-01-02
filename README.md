# gooos

An experimental x86_64 operating system written in **Go (TinyGo) + GNU assembly**. It boots from GRUB into an interactive shell, runs each user program in its own Ring 3 address space, schedules user programs on several CPUs, and has its own TCP/IP stack.

The kernel is built with TinyGo's `scheduler=none` and `gc=conservative`. In place of goroutines it has its own preemptive kernel threads (`src/kthread*.go`), and assembly is used only where the CPU demands it.

![gooos mascot](gooos_mascot2.png)

## Features

| Area | What is there |
|---|---|
| Boot | GRUB with Multiboot 1 on a BIOS or Multiboot 2 on UEFI, 32→64-bit transition, SMP bring-up with INIT-SIPI-SIPI (up to 17 CPUs) |
| Memory | 4-level paging with one PML4 per process, page allocator with a free stack, 4 MiB kernel heap under TinyGo's conservative GC |
| Interrupts and timers | 256-entry IDT, PIC pass-through to CPU 0, 100 Hz PIT and LAPIC timers (the LAPIC takes over if PIT interrupts do not arrive), IPIs for wake-up (`0xFC`) and preemption (`0xFB`) |
| Kernel threads | `KernelThread` with per-CPU FIFO queues, park/wake through `KEvent`, timed park, and bounded request queues. Kernel services run on CPU 0 only |
| SMP userspace | Programs started from the shell are spread over the other CPUs, which steal work from each other when idle. Preempted every 10 ms. The shell stays on CPU 0 |
| Processes and syscalls | ELF64 loader, Ring 3 via `iretq`, 40 system calls through `int 0x80`, 16 file descriptors per process, `exec` / `spawn` / `wait` / `waitpid` |
| Filesystem | In-memory and flat: 32 files of up to 256 KiB each. Contents are lost at power-off |
| Console | Serial (COM1) and VGA text output, or an 80x25 console drawn into the UEFI framebuffer. PS/2 and USB keyboards (xHCI, hubs, hot plug) with modifier and arrow keys, cell and cursor control for full-screen programs |
| Shell | `<` / `>` / `>>` redirection, pipelines, `&` background jobs, and more than 20 external programs, including a vi-like editor (`edit`), a Tiny C interpreter (`tinyc`), and `ps` |
| User runtime | Go programs with goroutines, channels, `select`, `time.Sleep`, and a conservative GC (1 MiB heap per process), on a small SDK in `user/gooos/` |
| Networking | Intel e1000 and Realtek RTL8125 drivers, ARP, IPv4, ICMP echo, UDP, and TCP with retransmission, flow control, and congestion control. Socket API for user programs, DHCP client, and a small HTTP downloader (`wget`) |
| Build-time checks | `make lint` rejects allocation and channel use in interrupt handlers. `make verify-globals` checks that the GC can see the scheduler's globals |

## Running the demos

Walkthroughs for the end-to-end user programs and networking
paths live under `docs/`:

- **[Networking demos (Paths A–E)](docs/networking_demos.md)** —
  kernel-builtin UDP echo, userspace `udpecho`, DHCP client,
  kernel TCP echo, userspace `tcpecho`/`tcpcli`. Includes the
  ASCII flow diagram, the "shell-on-serial" gotcha explanation,
  `netDiag` counter expectations, and the `scripts/test_tcp_*.sh`
  harness list.
- **[User programs (gochan / tinyc / edit)](docs/user_programs.md)**
  — non-networking Ring-3 demos. Covers the gochan pipeline + select
  demo, Tiny C interpreter fixtures, and the vi-like editor key
  bindings.

For the no-networking quick tour, `make run` + `help` at the
shell prompt is the fastest starting point — see the
**Run in QEMU** section below.

## Where assembly is used

Go cannot express certain CPU-level operations. These remain in assembly:

- **Boot** (`boot.S`): Multiboot header, 32→64-bit mode switch, page table setup, GDT load
- **AP trampoline** (`trampoline.S`): 16-bit real mode → 32-bit → 64-bit for the other CPUs
- **Interrupt stubs** (`isr.S`): 256 entry points that save registers, update the per-CPU depth counters, call the Go dispatcher, and `iretq`
- **Kernel-thread switch** (`kthread_switch.S`): saves and restores a `KernelThread`, including the hand-over between CPUs
- **Port I/O, CPU control, and spinlocks** (`stubs.S`): `outb`/`inb`, `cli`/`sti`/`hlt`, control registers, MSRs, `memcpy`/`memset`, `jumpToRing3`, `spinlockAcquire`/`spinlockRelease`
- **Synthetic ELF header** (`stubs.S`): fake `__ehdr_start` that the GC's `findGlobals()` reads
- **User startup** (`user/rt0.S`): `_start` and the system call wrappers
- **TinyGo runtime assembly** (`task_stack_amd64.S`, `runtime_asm_amd64.S`, in both `src/` and `user/`): copies of TinyGo's own files, needed because `tinygo build -o *.o` does not assemble them

## Architecture

```
+--------+  power-on
|  BIOS  | ---------------+
+--------+                |
                          v
                     +---------+   loads kernel.bin (ELF, multiboot1)
                     |  GRUB   | -----------------------------------+
                     +---------+                                    |
                                                                    v
                                          +-----------------------------+
                                          |  _start  (boot.S, .code32)  |
                                          |  - 16 KiB stack             |
                                          |  - PML4/PDP/PD (1 GiB ID)  |
                                          |  - CR3/CR4/EFER/CR0        |
                                          |  - lgdt + ljmp to 64-bit   |
                                          +--------------+--------------+
                                                         |
                                                         v
                                +------------------------------------------+
                                |  TinyGo runtime main (runtime_gooos.go)  |
                                |  - preinit(): mmap stub → heap init      |
                                |  - initAll(): package init               |
                                |  - callMain() → user main()              |
                                +--------------------+---------------------+
                                                     |
                                                     v
                              +----------------------------------------------+
                              |  main()  (main.go)                           |
                              |  - Serial, IDT, PIC, PIT, Keyboard, VM      |
                              |  - afterTicksInit() — timer-wheel dispatcher|
                              |  - SMP: INIT-SIPI-SIPI multi-core boot      |
                              |  - GDT + TSS (per-CPU kernel stacks)        |
                              |  - kschedInit() + spawn service kthreads    |
                              |  - Store user ELFs in filesystem            |
                              |  - Load sh.elf → Ring 3 shell (BSP)         |
                              +----------------------------------------------+
                                                     |
                                          (kernel work on the BSP, user programs on the APs)
                                                     |
                                                     v
+======================== BSP (CPU 0) =========================+    +============== AP 1..N-1 (Ring 3) ==============+
|                                                              |    |                                                |
|  ┌──── kschedQueues[0] (service tier, BSP-only) ──────────┐  |    |  ┌──── kschedQueuesRing3[ap] (Ring-3 only) ──┐  |
|  │                                                         │  |    |  │                                            │  |
|  │  kschedSpawnAt("fsTask", fsTask, 0)                    │  |    |  │  kschedSpawnRing3Wrapper(child) round-robins │  |
|  │   ↳ fsReqQueue MPSC ◀─ rank-13 spinlock                │  |    |  │   onto AP queues (1..N-1)                    │  |
|  │  kschedSpawnAt("timerDispatcher", ..., 0)              │  |    |  │                                            │  |
|  │   ↳ KEvent.Signal on expired timers                    │  |    |  │  apSchedulerEntry → kschedLoopRing3Only(ap)│  |
|  │  kschedSpawnAt("netRxLoop", ..., 0)                    │  |    |  │   pops Ring-3 host kthreads only           │  |
|  │   ↳ drains e1000 RX ring                               │  |    |  │   (kthreadHostedProc[t.Slot] != nil)       │  |
|  │  kschedSpawnAt("udpEcho", ..., 0)                      │  |    |  │                                            │  |
|  │  kschedSpawnAt("tcpRTOScanner", ..., 0)                │  |    |  │  AP↔AP kschedStealRing3 on empty queue     │  |
|  │  kschedSpawnAt("tcpEcho", ..., 0)                      │  |    |  │   (BSP excluded as source)                 │  |
|  │  kschedSpawnAt("netDiagLoop", ..., 0)                  │  |    |  │                                            │  |
|  └─── dispatched by kschedLoopOnce()  ─────────────────────┘  |    |  └────────────────────────────────────────────┘  |
|                       ▲                                       |    |                       ▲                          |
|                       │                                       |    |                       │                          |
|  ┌──── kschedQueuesRing3[0] (Ring-3, BSP) ─────────────────┐  |    |  ┌── Ring-3 worker process (e.g. cpuhog,     │  |
|  │                                                         │  |    |  │   markerprint, smpprobe child) ───────────┐│  |
|  │  Boot shell kthread:                                    │  |    |  │     $ exec'd via kschedSpawnRing3Wrapper  ││  |
|  │   kschedSpawnRing3WrapperOnBSP(sh.elf) → queue[0]       │  |    |  │     parks in KEvent.Wait / kschedTimedPark││  |
|  │   $ prompt — built-ins (help/echo/clear/exit) +         │  |    |  └────────────────────────────────────────────┘│  |
|  │   external ELF (`gooos.Exec`) round-robined to APs ───┐ │  |    |                                                  |
|  └─── dispatched by kschedLoopRing3OnlyOnce(0) ──────────┼─┘  |    |                                                  |
|       (BSP combined pump alternates service & Ring-3) ──┘    |    |                                                  |
|                                                              |    |                                                  |
|  Hardware IRQs (PIC pass-through, BSP-only):                 |    |                                                  |
|    IRQ0 PIT, IRQ1 PS/2 keyboard, IRQ11 e1000 → BSP ISRs      |    |                                                  |
|                                                              |    |                                                  |
+======================== BSP (CPU 0) =========================+    +================================================+
                  │                                                                  ▲
                  │  preempt-IPI vector 0xFB (BSP 100 Hz LAPIC timer broadcast) ────►│
                  │  wake-IPI    vector 0xFC (gooosWakeupCPU on cross-CPU push) ────►│
                  │                                                                  │
                  └──── Ring-3 host wake (KEvent.Signal → kschedWake → ─────────────┘
                        kschedPushRing3(t, t.OwnerCPU) → IPI 0xFC → AP pops → resume)
```

Notes:
- Service kernel threads run only on the BSP (CPU 0), and the APs run only the kernel threads that host Ring 3 processes.
- Hardware interrupts land on the BSP. A user process on an AP that needs I/O parks on a `KEvent`, and the BSP service thread signals it and wakes the AP with IPI `0xFC`.
- Set `userspaceSMP = false` in `src/preempt_config.go` to run every program on the BSP.

## Repository layout

```
gooos/
├── src/                # kernel source (Go + assembly)
├── user/               # userspace SDK (user/gooos/) and programs (user/cmd/*)
├── scripts/            # build helpers, lint/verify checks, test harnesses, TinyGo runtime patch
├── grub/grub.cfg       # GRUB Multiboot config
├── design_intro_doc/   # English design tour (start here)
├── docs/               # walkthroughs: networking, user programs, Docker
├── deepwiki/           # generated wiki of the code base
└── impldoc/            # per-feature design docs
```

## Prerequisites

Tested on **WSL2 Ubuntu 24.04** with:

- **TinyGo 0.40.1** (LLVM 20.1.1) — install from the official `.deb` or tarball at <https://github.com/tinygo-org/tinygo/releases>
- **binutils** (`as`, `ld`, `objdump`, `readelf`, `nm`) — via `build-essential`
- **Go 1.22** (`golang-go`) — used by TinyGo and by the ISR-safety lint
- **lld** — provides `ld.lld`
- **grub-pc-bin**, **grub-common** — provide `grub-file` and `grub-mkrescue`
- **xorriso**, **mtools** — required by `grub-mkrescue`
- **qemu-system-x86** — provides `qemu-system-x86_64`

Install in one shot:

```bash
sudo apt update
sudo apt install -y build-essential grub-pc-bin grub-common xorriso mtools qemu-system-x86 lld golang-go
# Then install TinyGo from the .deb release linked above.
```

### Alternative: Docker-based build environment

If you'd rather not install the toolchain on your host (or
want a build environment that stays reproducible long-term
against apt-repo / TinyGo-release decay), gooos ships a
[`Dockerfile`](Dockerfile) at the project root that bundles
all of the above on top of `ubuntu:24.04`. A prebuilt image
tarball is hosted at
[`https://ryogrid.net/dist/gooos-dev.tar.gz`](https://ryogrid.net/dist/gooos-dev.tar.gz)
for users who want to skip the local build step. See
**[docs/docker_dev_environment.md](docs/docker_dev_environment.md)**
for the full walkthrough — image acquire (load or build),
container run with a host bind mount for ISO extraction,
and host-side QEMU invocation. (QEMU itself is **not**
included in the image; the container only produces
`tmp/kernel.iso`.)

### User-writable TinyGo copy + runtime patches (required)

gooos needs changes to TinyGo's runtime, so the build uses a patched, user-writable copy at `$HOME/.local/tinygo0.40.1/`. Set `TINYGOROOT` to use another path.

```bash
# 1. Mirror the system TinyGo 0.40.1 into a user-writable location.
#    (Adjust the source path if your install puts TinyGo elsewhere.)
mkdir -p ~/.local/tinygo0.40.1
cp -a /usr/local/lib/tinygo0.40.1/. ~/.local/tinygo0.40.1/

# 2. Apply scripts/tinygo_runtime.patch.
bash scripts/patch_tinygo_runtime.sh
```

The script skips a tree that is already patched, so it is safe to run again. To undo the patch, delete the copy and repeat step 1.

The patch adds the bare-metal kernel and user runtimes (`runtime_gooos*.go`, `interrupt_gooos*.go`, `wait_gooos*.go`), makes the heap lock a gooos spinlock in `gc_blocks.go`, and adds stack-overflow and resume hooks to the task switcher. See [`08_build_config_and_tinygo_patch.md`](impldoc/no_goroutine_kernel_design/08_build_config_and_tinygo_patch.md) for the details.

## Build

```bash
make build
```

This lints the interrupt handlers, compiles the user programs under `user/cmd/`, embeds them in `src/user_binaries.go`, builds and links the kernel into `tmp/kernel.bin`, and checks the global layout. The two checks also run on their own:

```bash
make lint              # ISR-safety lint only
make verify-globals    # global-layout check only
```

## Run in QEMU

> Requires a display (WSLg, X server, or VNC) for VGA output. Serial output goes to the terminal.

```bash
make iso            # build the bootable GRUB ISO
make run            # single core, serial on stdio
make run-smp        # 4 cores
make run-net        # single core with an e1000 NIC and port forwards for the networking demos
```

After the kernel initializes, you get a shell prompt. `help` lists the built-in commands, and `ls` lists every file, including the programs (`*.elf`), which you start by name without the extension:

```
$ echo hello > out.txt
$ cat out.txt
hello

$ cat hello.txt
Hello from the gooos filesystem!
This is a test file.

$ hello
Hello, World from gooos userspace!
```

## Run on a real machine

gooos can boot from a USB stick on a UEFI PC and run entirely in memory. The target is the GMKtec G10 mini PC, and so far this has been tested in QEMU only.

```bash
make usb-image      # tmp/gooos-usb.img
```

**[docs/real_machine_usb_boot.md](docs/real_machine_usb_boot.md)** explains how to make the stick (also without erasing it, and from WSL2), what to expect on the first boot, and what to do if something does not work.

## Tests

The harnesses are `scripts/test_*.sh`. Most of them boot the kernel in headless QEMU and check the serial log, and some flip a flag in `src/preempt_config.go` and rebuild the kernel first. For example:

```bash
bash scripts/test_spinlock_contention.sh   # host only, no TinyGo or QEMU
bash scripts/test_kthread_handoff.sh       # moving threads between CPUs, 10 boots
bash scripts/test_pipe_shell.sh            # pipelines that have to wait, on 1 and 4 CPUs
make test-net                              # networking smoke test
bash scripts/test_uefi_boot.sh             # USB image under UEFI, needs the ovmf package
bash scripts/test_memmap.sh                # memory map handling, runs on the host
```

## Known limitations

- **About 24 programs per boot on multiple CPUs.** The APs do not return the kernel-thread slots of finished programs, so the kernel stops with `KTHREAD POOL EXHAUSTED (cap=32)`.
- **Goroutines in one user program can starve each other.** A blocking system call stops the whole process. Preemption between goroutines through `SIGALRM` (`gooos.Sigaction`) works only for programs on CPU 0, so not for programs that the shell starts on multiple CPUs.
- **Sleep granularity is 10 ms.** `time.Sleep` rounds up to the next 100 Hz tick.
- **Shell job control is minimal.** There is no `jobs` / `fg` / `bg`, Ctrl-C, or stderr redirection.
- **US keyboard layout only.**
- **No DNS resolver.** `wget` takes only `http://` URLs with an IPv4 address.

## Documentation

- **[design_intro_doc/](design_intro_doc/README.md)**: start here. Eleven chapters that link each textbook OS concept to the file and function in gooos that implements it
- **[deepwiki/](deepwiki/README.md)**: generated wiki of the code base
- **[docs/networking_demos.md](docs/networking_demos.md)**, **[docs/user_programs.md](docs/user_programs.md)**: demo walkthroughs
- **[docs/real_machine_usb_boot.md](docs/real_machine_usb_boot.md)**: booting from a USB stick on a real machine. Design in [impldoc/real_machine/](impldoc/real_machine/00_overview.md), state of the work in [TODO-REAL-MACHINE.md](TODO-REAL-MACHINE.md)
- **[docs/docker_dev_environment.md](docs/docker_dev_environment.md)**: Docker-based build environment
- **[impldoc/](impldoc/)**: per-feature design docs. Some describe earlier designs; for the current kernel, see [`no_goroutine_kernel_design/`](impldoc/no_goroutine_kernel_design/00_index.md)

## License

[MIT License](LICENSE) — Copyright (c) 2026 Ryo Kanbayashi.

## Acknowledgements

- OSDev Wiki articles on **Multiboot**, **Setting Up Long Mode**, **IDT**, **PIC**, **PIT**, **PS/2 Keyboard**, **Paging**, **TSS**, and **SMP** are the canonical references for the hardware interfaces this project implements.
- **TinyGo** for making it plausible to write OS code in Go with minimal runtime dependencies.
- **OpenBSD's `rge` driver** by Kevin Lo (ISC licence) is the source of the RTL8125 driver, and **Spleen** by Frederic Cambus (BSD 2-Clause) is the console font.
