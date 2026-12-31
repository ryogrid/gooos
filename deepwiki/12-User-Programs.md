# User Programs

<details>
<summary>Relevant source files</summary>

- [`user/Makefile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/Makefile)
- [`user/cmd/sh/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/main.go)
- [`user/cmd/sh/parse.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/parse.go)
- [`user/cmd/edit/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/edit/main.go)
- [`user/cmd/tinyc/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/tinyc/main.go)
- [`user/cmd/wget/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/wget/main.go)
- [`user/gooos/proc.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/proc.go)
- [`user/rt0.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/rt0.S)
- [`user/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/target.json)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`src/process.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/process.go)
- [`src/fd.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/fd.go)
- [`scripts/embed_elfs.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/embed_elfs.sh)

</details>

The directory `user/cmd` holds 22 programs that run in Ring 3 on top of the gooos kernel: a shell, a full-screen editor, a small C interpreter, six file and process utilities, five network programs, and eight probes for goroutines, sleeping and process scheduling. Each subdirectory is one TinyGo `package main` and becomes one ELF file. The list is the variable `CMDS` in `user/Makefile`. The files are embedded in the kernel image, and `src/main.go:main` copies them into the in-memory file system at boot, so `user/cmd/wc` is available as the file `wc.elf`.

Control enters this layer once: `src/userspace.go:setupUserspace` loads `sh.elf`. With the committed build flags every other program is started by a running program, almost always the shell. (`smpprobe` also starts copies of itself.) A program receives one argument string and a table of open descriptors, and it leaves behind an exit code, console output and files. All kernel contact goes through the SDK package `user/gooos`, described in [11 Userspace Runtime and SDK](11-Userspace-Runtime-and-SDK.md), and from there through `int 0x80` into the handlers of [8 Processes and System Calls](8-Processes-and-System-Calls.md).

## Components

- [12.1 Shell](12-User-Programs/12.1-Shell.md): `sh`. Reads a line, parses redirection, pipelines and a trailing `&`, runs four built-ins itself and starts everything else as `<name>.elf`.
- [12.2 Modal Text Editor](12-User-Programs/12.2-Modal-Text-Editor.md): `edit`. A vi-like editor for one file, with Normal, Insert and Command modes. It is the only program that uses raw key events and draws cells on the VGA screen directly.
- [12.3 Tiny C Interpreter](12-User-Programs/12.3-Tiny-C-Interpreter.md): `tinyc`. Lexer, recursive-descent parser and tree-walking evaluator for a small integer-only C dialect. The boot code also creates four example sources.
- [12.4 File and Process Utilities](12-User-Programs/12.4-File-and-Process-Utilities.md): `ls`, `cat`, `wc`, `ps`, `hello` and `fdprobe`, together with `src/ps.go`, the kernel half of `ps`.
- [12.5 Network Programs](12-User-Programs/12.5-Network-Programs.md): `dhcp` configures the kernel's IPv4 settings, `wget` downloads a file over HTTP/1.0, `tcpcli` is a one-shot TCP client, `tcpecho` and `udpecho` are echo servers.
- [12.6 Concurrency and Scheduling Probes](12-User-Programs/12.6-Concurrency-and-Scheduling-Probes.md): `gochan`, `goprobe`, `sleeptest`, `yieldtest`, `smpprobe`, `cpuhog`, `markerprint` and `userpreempt`. They print marker lines that a person or a script checks.

## Subsystem diagram

Solid arrows are calls or data. The dotted arrows show how a program gets from source to the file system.

```mermaid
flowchart TD
    MK["user/Makefile: CMDS, one ELF each"] -.-> EMB["scripts/embed_elfs.sh -> src/user_binaries.go"]
    EMB -.->|"fsCreate, fsWrite in src/main.go"| FS

    SU["src/userspace.go: setupUserspace"] -->|"loads sh.elf"| SH["user/cmd/sh"]
    SH -->|"Exec, Spawn, Wait"| SPAWN["src/process.go: elfSpawn, processWait"]
    SPAWN -->|"reads the ELF image"| FS["src/fs.go: in-memory files"]
    SPAWN --> ED["user/cmd/edit"]
    SPAWN --> TC["user/cmd/tinyc"]
    SPAWN --> UT["user/cmd: ls, cat, wc, ps, hello, fdprobe"]
    SPAWN --> NET["user/cmd: dhcp, wget, tcpcli, tcpecho, udpecho"]
    SPAWN --> PR["user/cmd: eight probes"]

    ED --> SDK["user/gooos: SDK wrappers"]
    TC --> SDK
    UT --> SDK
    NET --> SDK
    PR --> SDK
    SDK -->|"int 0x80"| SC["src/userspace.go: system call handlers"]
    SC --> FD["src/fd.go: console, files, pipes"]
    SC --> SOCK["src/netsock.go: sockets"]
    SC -->|"sys_yield, sys_sleep"| SCHED["src/kthread_sched.go, src/afterticks.go"]
    FD --> FS
```

The shell uses the same SDK for its own calls. The diagram draws only its process calls, because they are what connects the other boxes.

## Data flow

The programs do not know each other. They cooperate through files and descriptors that the shell sets up. This session uses three of them:

```text
$ edit p.tc
$ tinyc p.tc > out
$ cat out
```

```mermaid
sequenceDiagram
    participant SH as "sh"
    participant K as "kernel (process.go, fd.go, fs.go)"
    participant ED as "edit"
    participant TC as "tinyc"
    participant CA as "cat"

    SH->>K: Exec("edit.elf", "p.tc")
    K->>ED: elfSpawn, then foreground process
    ED->>K: ReadKey per key, Open and Write on :w
    ED-->>K: main returns, sys_exit(0)
    K-->>SH: exit code 0
    SH->>K: Dup2 saves slots 0 and 1, Open("out"), Dup2 to slot 1
    SH->>K: Exec("tinyc.elf", "p.tc")
    K->>TC: elfSpawn copies the shell's descriptors
    TC->>K: ReadFile("p.tc")
    TC->>K: Print writes to slot 1, which is the file
    TC-->>K: sys_exit(0)
    K-->>SH: exit code 0
    SH->>K: Dup2 restores the console
    SH->>K: Exec("cat.elf", "out")
    K->>CA: elfSpawn
    CA->>K: ReadFile("out"), Print to the console
    CA-->>K: sys_exit(0)
    K-->>SH: exit code 0
```

1. **Read and parse.** `user/cmd/sh/main.go:main` prints the prompt and calls `gooos.ReadLine`. `user/cmd/sh/parse.go:parsePipeline` turns the line into stages with argument lists and redirection targets.
2. **Redirect.** For `> out`, `user/cmd/sh/main.go:executeCmdLine` opens the file and puts it into the shell's own slot 1. The started program needs no code for redirection.
3. **Start.** `user/cmd/sh/main.go:runCommand` appends `.elf` to the first word, joins the other words with spaces and calls `user/gooos/proc.go:Exec`. In the kernel, `src/process.go:elfSpawn` reads the image from the file system, builds a new address space, copies the parent's descriptor table except sockets, stores the argument string and queues a new kernel thread for the process.
4. **Run.** `_start` in `user/rt0.S` calls the TinyGo entry point, which reaches the program's `main`. A program that takes arguments calls `gooos.Args`, which copies the argument string back out of the kernel (`src/userspace.go:sysGetargsHandler`).
5. **Wait.** Meanwhile `src/process.go:processWait` has made the child the foreground process, the only one that may read the keyboard. The shell's thread sleeps in steps of one 10 ms tick until the child has exited.
6. **End.** If `main` returns, `_start` calls `sys_exit` with code 0. A program that wants another code calls `gooos.Exit`. The shell compares the result with -1 only, which it reports as `sh: command not found`.

A pipeline or a background job takes the same path with `gooos.Spawn`, which returns the child's PID without waiting. The shell collects the child later with `gooos.Wait` or `gooos.Waitpid`.

## Shared data types

The programs share no Go types of their own, because each is a separate `package main`. What they have in common is the contract with the parent process: a program name, one argument string, the descriptor slots and an exit code. Two sets of types carry it. The structures used by one program only, or by one program and the SDK, are quoted on the child pages, for example `ProcInfo` in 12.4 and `UDPInfo` in 12.5.

### `user/cmd/sh/parse.go:cmdLine` and `pipeline`

```go
type cmdLine struct {
	argv       []string // [0] = command name; [1..] = args
	stdinFile  string   // "" if no '<'
	stdoutFile string   // "" if no '>'/'>>'
	appendOut  bool     // true if '>>'
}

// ...
type pipeline struct {
	stages     []cmdLine
	background bool
}
```

This is a command before it is started. `argv[0]` selects the ELF file. `argv[1:]` is flattened by `user/cmd/sh/parse.go:joinArgs`, so the word boundaries do not survive. The two file names never reach the program, which only sees the descriptors they led to.

### `src/process.go:Process` (excerpt)

```go
type Process struct {
	ExitCode    uintptr
	Exited      uint32
	ArgString   [256]byte
	ArgLen      int
	// ...
	parent  *Process     // nil for the boot shell
	exitCh  chan uintptr // parent waits here; child sends exit code
	poolIdx int          // ring3StackPool slot index, -1 if none
	// ...
	fds [procMaxFDs]FileDesc
	// ...
	pid uint32
	// ...
}
```

This is the same command after it has been started, seen from the kernel.

- `ArgString` and `ArgLen` hold the argument string. Anything beyond 256 bytes is dropped without an error.
- `fds` has 16 slots. By convention 0 is standard input, 1 standard output and 2 standard error. `elfSpawn` copies the parent's entries.
- `ExitCode` is valid once `Exited` is 1. `processWait` polls `Exited`. The comment on `exitCh` describes the older path: `src/process.go:processExit` skips the send when it runs on a kernel thread, as every process now does.
- `parent` is nil and `pid` is 0 only for the boot shell. When that shell exits, CPU 0 halts.

### `src/fd.go:FileDesc`

```go
type FileDesc interface {
	Read(buf []byte) (int, fdErr)
	Write(buf []byte) (int, fdErr)
	Close() fdErr
}
```

Every slot holds one of these: the console, an open file, a pipe end or a socket. `cat` therefore runs the same `gooos.Read` loop whether its input is the keyboard, a file after `<` or a pipe. The implementations are described in [9 Files, Pipes and Console I/O](9-Files-Pipes-and-Console-I-O.md).

## Key design decisions

- **Adding a program takes three steps.** Create `user/cmd/<name>/main.go`, add the name to `CMDS`, and add an `fsCreate`/`fsWrite` pair for `userElf_<name>` in `src/main.go:main`. There is no search path and no registry: the shell finds a program because a file called `<name>.elf` exists. A program image can be at most 262144 bytes (`scripts/embed_elfs.sh`). The file system has 32 slots, of which 27 are in use after boot.
- **One string, not a list.** `edit`, `tinyc`, `cat` and `wc` take the whole argument string as one file name. Only `wget` and `tcpcli` split it. The shell has no quoting.
- **Goroutines stay inside a process.** User programs are built with `"scheduler": "tasks"` (`user/target.json`), a cooperative scheduler in the program itself. The kernel runs a process as one thread, so a blocking system call stops all its goroutines. Only `gochan`, `goprobe` and `userpreempt` start goroutines.
- **No program can stop another.** There is no system call for it. `tcpecho`, `udpecho` and in practice `cpuhog` never end, and started without `&` they keep the prompt until the machine is reset.
- **Files are the only lasting result, and only until reboot.** `edit`, `wget`, `dhcp` and shell redirection create files. Nothing can delete one, and all of them live in memory.
- **Error text goes to standard output.** The programs report errors with `gooos.Println`, which writes to slot 1, so messages follow redirections and pipes.

Three findings matter for the whole section. They were read from the code and not reproduced in a running system:

- With two or more CPUs, a process that exits does not give back its kernel-thread slot, and there are only 32, so a long session ends with a halted CPU ([12.1](12-User-Programs/12.1-Shell.md), [12.6](12-User-Programs/12.6-Concurrency-and-Scheduling-Probes.md)).
- Pipes between programs still block on Go channels in the kernel, which source comments say fails in the present build ([12.4](12-User-Programs/12.4-File-and-Process-Utilities.md)).
- `sh`, `edit` and `tinyc` consist of several files, but `user/Makefile` rebuilds a program only when its `main.go`, the SDK or a shared build file changes ([12.1](12-User-Programs/12.1-Shell.md), [12.3](12-User-Programs/12.3-Tiny-C-Interpreter.md)).

The build path from source to embedded image is in [2 Build System and Toolchain](2-Build-System-and-Toolchain.md), the kernel side of the network programs in [10 Networking](10-Networking.md), and the scripts that drive these programs in [13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md).

Sources:

- `user/Makefile`
- `user/cmd/sh/main.go`
- `user/cmd/sh/parse.go`
- `user/cmd/edit/main.go`
- `user/cmd/tinyc/main.go`
- `user/cmd/wget/main.go`
- `user/gooos/proc.go`
- `user/rt0.S`
- `user/target.json`
- `src/main.go`
- `src/userspace.go`
- `src/process.go`
- `src/fd.go`
- `scripts/embed_elfs.sh`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
