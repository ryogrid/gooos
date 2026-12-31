# Build System and Toolchain

<details>
<summary>Relevant source files</summary>

- [`Makefile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/Makefile)
- [`user/Makefile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/Makefile)
- [`src/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/target.json)
- [`user/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/target.json)
- [`Dockerfile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/Dockerfile)
- [`scripts/embed_elfs.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/embed_elfs.sh)
- [`scripts/verify_globals.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/verify_globals.sh)
- [`src/user_binaries.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/user_binaries.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/fs.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/fs.go)
- [`src/preempt_config.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_config.go)

</details>

The gooos build produces one file that boots: `tmp/kernel.iso`. It holds GRUB and
`tmp/kernel.bin`, and the kernel binary in turn contains every user program as a
byte array. The build is therefore two TinyGo builds in a row. `user/Makefile`
compiles 22 programs into ELF files, `scripts/embed_elfs.sh` rewrites those files
as Go source in `src/user_binaries.go`, and the top-level `Makefile` compiles that
source together with the rest of `src/`, links it with eight assembled `.S` files
under `src/linker.ld`, and packages the result.

What goes in is the source tree, a TinyGo 0.40.1 tree that has been patched
beforehand, and the host tools `as`, `ld.lld`, `go` and `grub-mkrescue`. What
comes out goes to two places: QEMU, started by the `run*` targets, and the test
scripts in `scripts/`, most of which build an ISO themselves. The kernel has
no run-time configuration: the two `target.json` files and the constants in the Go
source decide what is built.

## Components

- [2.1 Makefile Targets and Kernel Linking](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md):
  every `make` target and variable, the kernel compile and link commands, and the
  memory layout that `src/linker.ld` fixes.
- [2.2 TinyGo Runtime Patch](2-Build-System-and-Toolchain/2.2-TinyGo-Runtime-Patch.md):
  how `scripts/patch_tinygo_runtime.sh` changes the TinyGo tree, and which parts of
  the patch each of the two targets compiles.
- [2.3 User Program Build and ELF Embedding](2-Build-System-and-Toolchain/2.3-User-Program-Build-and-ELF-Embedding.md):
  the path from `user/cmd/<name>/main.go` to a `userElf_*` array, the address layout, and how to add a program.
- [2.4 Build-Time Safety Checks](2-Build-System-and-Toolchain/2.4-Build-Time-Safety-Checks.md):
  the interrupt-handler linter and the two checks on where garbage collector roots
  are placed.
- [2.5 Docker Build Environment](2-Build-System-and-Toolchain/2.5-Docker-Build-Environment.md):
  an Ubuntu 24.04 image with the tools, a patched TinyGo and a pinned clone, no QEMU.
- [2.6 Compile-Time Feature Flags](2-Build-System-and-Toolchain/2.6-Compile-Time-Feature-Flags.md):
  the boolean constants that select the scheduling model and the test probes, and
  how the test scripts edit them.

## Subsystem diagram

Solid arrows are the path of `make iso`. Dashed arrows are preparation steps, and
the checks that only `make build` adds.

```mermaid
flowchart TD
    DF["Dockerfile"] -.->|"runs once per image"| PS["scripts/patch_tinygo_runtime.sh"]
    PS -.->|"applies tinygo_runtime.patch"| TG["TinyGo tree at TINYGOROOT"]
    UC["user/cmd, user/gooos"] --> UM["user/Makefile"]
    UT["user/target.json"] --> UM
    TG --> UM
    UM --> VU["scripts/verify_globals_user.sh"]
    VU --> EM["scripts/embed_elfs.sh"]
    EM --> UB["src/user_binaries.go"]
    UB --> KM["Makefile: kernel_go.o"]
    TG --> KM
    KT["src/target.json"] --> KM
    FL["src/preempt_config.go"] --> KM
    LI["scripts/lint_isr.go"] -.->|"make build only"| KM
    KM --> LK["Makefile: kernel.bin"]
    AS["src/*.S, src/linker.ld"] --> LK
    LK -.->|"make build only"| VK["scripts/verify_globals.sh"]
    LK --> IS["Makefile: kernel.iso"]
    GC["grub/grub.cfg"] --> IS
    IS --> QE["QEMU: run targets, scripts/test_*.sh"]
```

The neighbours of this section are
[3 Boot and Kernel Initialization](3-Boot-and-Kernel-Initialization.md), which
starts where GRUB enters `src/boot.S:_start`,
[9 Files, Pipes and Console I/O](9-Files-Pipes-and-Console-I-O.md), whose in-memory
file system receives the embedded programs, and
[13 QEMU Test Harnesses](13-QEMU-Test-Harnesses.md).

## Data flow

1. **Prepare TinyGo, once.** `scripts/patch_tinygo_runtime.sh` adds the gooos
   runtime files to a user-writable TinyGo tree. The `Dockerfile` does this while
   building the image. Outside Docker it is a manual step: no make target runs the
   script or checks that it was run.
2. **Build the user programs.** `Makefile:embed-user` depends on `user`, which runs
   `$(MAKE) -C user all`. For each name in `user/Makefile:CMDS`, TinyGo compiles one
   command to a `.o` under `user/target.json`, and `ld.lld` links it with three
   assembled files.
3. **Check each program.** The last line of the same rule runs
   `scripts/verify_globals_user.sh` on the new ELF.
4. **Embed.** `scripts/embed_elfs.sh` stops if a file is larger than
   `scripts/embed_elfs.sh:MAX_ELF_SIZE`. Otherwise it writes the bytes of every
   `user/build/*.elf` into `src/user_binaries.go`.
5. **Compile the kernel.** TinyGo turns the whole `src` package into
   `tmp/kernel_go.o` under `src/target.json`. The flag constants take effect here.
6. **Link.** `ld.lld` joins that object with the eight assembled `.S` files into
   `tmp/kernel.bin`. TinyGo never does the final link, neither here nor in step 2.
7. **Package.** The rule for `Makefile:KERNEL_ISO` copies the kernel and
   `grub/grub.cfg` into `tmp/isodir` and calls `grub-mkrescue`.
8. **Boot.** `src/main.go:main` copies each `userElf_*` array into the in-memory
   file system, from which the ELF loader starts the shell.

`make build` and `make iso` are two different selections of these steps:

```make
build: lint embed-user $(KERNEL_BIN) verify-globals
# ...
iso: embed-user $(KERNEL_ISO)
```

`build` checks the kernel source and binary but stops before step 7. `iso` makes
the image but leaves out `lint` and `verify-globals`.

## Shared data types

The components mostly pass files to each other. The child pages assume these formats.

### Target descriptions

Both files configure TinyGo, and both choose the conservative garbage collector
and switch off MMX, SSE and AVX code. Two lines make the difference between kernel
and user code. From `src/target.json`:

```json
    "build-tags": ["gooos", "baremetal", "kernelspace"],
    // ...
    "scheduler": "none",
```

From `user/target.json`:

```json
  "build-tags": ["gooos", "baremetal"],
  // ...
  "scheduler": "tasks",
```

- `kernelspace` selects which half of the patched runtime is compiled: one that
  executes `cli`, `hlt` and port writes, or one that issues system calls.
- `scheduler` decides whether goroutines exist. User programs have them. The kernel
  does not, and runs on its own [kernel threads](6-Kernel-Threads.md).

### Embedded programs: `src/user_binaries.go`

The generated file holds one array per program and nothing else:

```go
// cat.elf (77280 bytes)
var userElf_cat = [...]byte{
```

`src/main.go:main` refers to each array by name. A program that is embedded but not
listed there never reaches the file system.

### The slot a program must fit: `src/fs.go:FileEntry`

```go
type FileEntry struct {
	name string
	data [maxFileData]byte
	size int
	used bool
}
```

`data` is a fixed array of `src/fs.go:maxFileData` = 262,144 bytes, which is why
the embedding step has a size limit. `MAX_ELF_SIZE` in the shell script repeats the
number, and the two are kept equal by hand. `used` marks an occupied slot, and
`size` says how much of `data` is valid.

### The globals window

Both linker scripts export `_globals_start` and `_globals_end` around `.data` and
`.bss`. The collector takes this range as its roots, and the two `verify_globals`
scripts compare selected symbols with it, in the kernel for example
`src/kthread_pool.go:kthreadPool`. A pointer stored in a global outside the window
would not keep its object alive.

### Feature flags: `src/preempt_config.go`

The flags are untyped boolean constants. Three are `true` in the committed tree and
describe the system documented in this wiki:

```go
const preemptEnabled = true
const uniprocessorKernel = true
const userspaceSMP = true
```

`uniprocessorKernel` keeps kernel service threads on CPU 0, `userspaceSMP` sends
processes started by the shell to the other CPUs when there are any, and
`preemptEnabled` lets the timer force a reschedule. Every flag named `run*` is
`false`.

## Key design decisions

- **Programs travel inside the kernel.** There is no disk image to build, but any
  change to a user program means a new kernel compile. `embed-user` rewrites
  `src/user_binaries.go` on every call, so `make build` and `make iso` recompile the
  kernel even when nothing changed.
- **One TinyGo tree serves both sides.** The top-level `Makefile` exports
  `TINYGOROOT` to the sub-make. `user/Makefile` has a different default
  (`$(HOME)/.local/tinygo` instead of `tinygo0.40.1`), which applies only when it is
  called directly.
- **TinyGo stops at an object file.** Its own runtime assembly is not included in
  such an object, so both sides carry the pieces they need as `.S` files in `src/`
  and `user/`.
- **Flags are source code.** There is no `make` option for them. Test scripts edit
  `src/preempt_config.go` with `sed` and restore it afterwards, so an aborted test
  can leave a changed file behind.
- **Some comments describe an earlier kernel.** The head of the `Makefile` gives
  TinyGo's multi-core goroutine scheduler as the reason for using 0.40.1. The
  committed kernel target has `"scheduler": "none"`.

Three things to know before relying on a build:

- After editing something in `user/`, run `make iso` and not only `make run`: the
  `run*` targets do not rebuild user programs
  ([2.1](2-Build-System-and-Toolchain/2.1-Makefile-Targets-and-Kernel-Linking.md#edge-cases-and-invariants)).
- An image that was never built with `make build` has passed neither the interrupt
  linter nor the kernel globals check
  ([2.4](2-Build-System-and-Toolchain/2.4-Build-Time-Safety-Checks.md)).
- The Docker image builds the commit named by `Dockerfile:GOOOS_REV`, neither your
  working tree nor, by default, the commit described here
  ([2.5](2-Build-System-and-Toolchain/2.5-Docker-Build-Environment.md)).

Sources:

- `Makefile`
- `user/Makefile`
- `src/target.json`
- `user/target.json`
- `Dockerfile`
- `scripts/embed_elfs.sh`
- `scripts/verify_globals.sh`
- `src/user_binaries.go`
- `src/main.go`
- `src/fs.go`
- `src/preempt_config.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
