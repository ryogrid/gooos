# QEMU Test Harnesses

<details>
<summary>Relevant source files</summary>

- [`Makefile`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/Makefile)
- [`scripts/harness_lib.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/harness_lib.sh)
- [`scripts/test_net.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/test_net.sh)
- [`scripts/test_smp_release_gate.sh`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/scripts/test_smp_release_gate.sh)
- [`src/preempt_config.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/preempt_config.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/net.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/net.go)
- [`src/udp.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/udp.go)
- [`user/cmd/sh/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/main.go)

</details>

gooos is tested by booting it. The directory `scripts` holds 33 Bash scripts named `test_*.sh`. Of these, 32 start `qemu-system-x86_64` with `tmp/kernel.iso` as its CD, collect what the guest writes to its serial port, and search that text for fixed marker strings. The remaining one, `scripts/test_smp_release_gate.sh`, starts no guest itself: it runs eight of the others many times and computes pass rates. There is no test framework. The scripts share one helper function, in `scripts/harness_lib.sh`, and otherwise repeat the same habits.

Control enters when a person starts a script from the repository root. Only two scripts have a Makefile target, `Makefile:test-net` and `Makefile:test-net-tap`. A script gets its stimulus into the guest in one of four ways: it lets the guest boot and only listens, it builds a kernel with a probe constant switched on, it types keys through the QEMU monitor, or it sends network packets. Results leave the guest as serial text (network scripts also compare the reply they receive) and leave the script as an exit status, a printed `result:` line in most scripts, and log or JSON files. This page was written from the scripts; none of them was run.

## Components

- [13.1 Harness Conventions and the Release Gate](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md): the flip, build, boot, poll and restore pattern, `scripts/harness_lib.sh`, the kernel-thread smoke test, the multi-boot check and the release gate.
- [13.2 SMP and Preemption Harnesses](13-QEMU-Test-Harnesses/13.2-SMP-and-Preemption-Harnesses.md): eight scripts that look for work on the application processors (APs) or for a CPU-bound program being interrupted, with the result each should give on the committed kernel.
- [13.3 Shell and Keyboard Harnesses](13-QEMU-Test-Harnesses/13.3-Shell-and-Keyboard-Harnesses.md): six scripts that check the boot to the shell, typed commands, `ps`, background jobs and the error messages of `wget`.
- [13.4 Sleep and Goroutine Probe Harnesses](13-QEMU-Test-Harnesses/13.4-Sleep-and-Goroutine-Probe-Harnesses.md): seven scripts around the user programs `goprobe` and `sleeptest`, four of which boot repeatedly and report a pass rate.
- [13.5 Network and TCP Harnesses](13-QEMU-Test-Harnesses/13.5-Network-and-TCP-Harnesses.md): nine scripts that attach an emulated e1000 card and send UDP or TCP payloads to echo servers in the guest.

| Group | Scripts | Edits `src/preempt_config.go` | Stimulus | CPUs |
|---|---|---|---|---|
| 13.1 | 3, including the gate | `test_kthread_smoke.sh` only | boot, probe constant | 4 |
| 13.2 | 8 | 7 | probe constant; `sendkey` in `test_smp_stability_sample.sh` | 4 |
| 13.3 | 6 | none | `sendkey`; boot only in `test_keyboard_reliability.sh` | 4 in three scripts, QEMU's default in three |
| 13.4 | 7 | 6 | probe constant; `sendkey` in `test_goprobe_hmp.sh` | 4 |
| 13.5 | 9 | none | packets; also `sendkey` in `test_tcp_phase5.sh` | QEMU's default |

## Subsystem diagram

```mermaid
flowchart TD
    GATE["scripts/test_smp_release_gate.sh"] -->|"6 of 8 entries"| SMP["13.2: test_smp_basic.sh, test_smp_shell_*.sh, test_preempt_*.sh, ..."]
    GATE -->|"2 of 8 entries"| SLP["13.4: test_sleeptest_*.sh, test_goprobe_*.sh"]
    MK["Makefile: test-net, test-net-tap"] --> NT["13.5: test_net*.sh, test_tcp_*.sh"]
    KB["13.3: test_ps.sh, test_shell_*.sh, test_run_smp_keyboard.sh, ..."]
    SM["13.1: test_kthread_smoke.sh"]
    LIB["scripts/harness_lib.sh"] -->|"repairs"| CFG["src/preempt_config.go"]
    SMP -->|"sed"| CFG
    SLP -->|"sed"| CFG
    SM -->|"sed"| CFG
    CFG -->|"make iso"| ISO["tmp/kernel.iso"]
    ISO -->|"-cdrom"| Q["qemu-system-x86_64"]
    KB -->|"sendkey"| KEY["src/keyboard.go"]
    NT -->|"nc through hostfwd"| NET["src/net.go"]
    Q -->|"boots"| MAIN["src/main.go"]
    MAIN -->|"probe threads print"| LOG["serial log in tmp/"]
    MAIN -->|".autorun.sh"| SH["user/cmd/sh/main.go"]
    KEY -->|"typed line"| SH
    SH -->|"programs print"| LOG
    NET -->|"markers, diagnostics"| LOG
    LOG -->|"exit status of each script"| JSON["tmp/release_gate.json"]
```

The diagram leaves out some smaller connections. Every script group starts QEMU itself and reads its own log. One script each in 13.2, 13.4 and 13.5 also uses `sendkey`. `scripts/test_smp_multi_boot.sh` (13.1) only boots the existing ISO several times. The last edge applies only to the eight harnesses that the gate runs; the gate reads their exit status, not the logs.

## Data flow

### A probe harness under the release gate

This is the longest path. A harness started by hand begins at step 3.

1. `scripts/test_smp_release_gate.sh` exits at once with status 0 if `src/preempt_config.go` contains `const userspaceSMP = false`. With the committed value `true` it goes on.
2. It creates `tmp/`, calls `scripts/harness_lib.sh:harness_recover_stale_backup`, and loops over `scripts/test_smp_release_gate.sh:HARNESSES`, running each entry `ITERATIONS` times (default 50) under `timeout 180`.
3. The harness copies `src/preempt_config.go` to a backup in `tmp/` and uses `sed` to change one or two constants from `false` to `true`.
4. It runs `make iso`. `Makefile:iso` rebuilds the user programs, embeds them in the kernel source, compiles the kernel and writes `tmp/kernel.iso`.
5. QEMU boots the image. `src/main.go:main` tests the constants. For most user-program probes it writes a small script to `.autorun.sh` in the RAM filesystem and passes `--autorun` to the shell, where `user/cmd/sh/main.go:runAutorunIfPresent` runs it line by line. The other probes are kernel threads that `src/main.go:bootActivatePostShellReady` starts after the shell has reported that it is ready; one of them can launch `markerprint` and `cpuhog`.
6. Kernel and programs print markers. QEMU writes COM1 to a file, and the harness searches that file with `grep` until the markers are there or its time limit ends.
7. The harness kills QEMU, puts the config back, and exits with 0 or 1.
8. The gate counts the exit statuses. On a failure it copies the harness's serial log, if it finds one under the expected name. At the end it writes `tmp/release_gate.json` and exits with 0 only if every harness reached `THRESHOLD_PERCENT` (default 95).

### A network harness

`scripts/test_net.sh` changes no source. It uses the ISO that is present, or builds one if there is none, and has a request and a reply to compare as well as a log to read.

```mermaid
sequenceDiagram
    participant H as "scripts/test_net.sh"
    participant Q as "QEMU, user-mode network"
    participant B as "main() on the boot path"
    participant R as "netRxLoop thread"
    participant U as "udpEcho thread"
    participant D as "netDiagLoop thread"
    H->>Q: start in background, hostfwd udp 9999 to guest 7
    Q->>B: boot
    B-->>H: serial: PCI, MAC, link, NET, ARP lines and two self-tests
    U-->>H: serial: "UDP echo: listening on port 7"
    H->>Q: nc -u 127.0.0.1 9999 sends hello-gooos-TIME
    Q->>R: frame in the receive ring
    R->>U: datagram queued for port 7
    U->>Q: udpSend() returns the same bytes
    Q-->>H: nc writes tmp/udp_echo_response.txt
    D-->>H: serial: "=== Network Diagnostics ===" to "=== end ==="
    H->>Q: kill and wait
    H->>H: nine marker counts and the payload decide PASS or FAIL
```

The first set of lines comes from `src/main.go:main`, which calls `pciInit`, `e1000Init`, `netInit`, `testNetBuf` and `testICMPEchoReply` in that order. The listener line comes later, from the thread `src/udp.go:udpEchoServer`, once the boot CPU (BSP) dispatches kernel threads. `src/net.go:netRxLoop` receives the frame, and `src/net.go:netDiag` prints the diagnostics block about 5 seconds after its thread starts. The script waits for the end of that block because the block is part of the verdict.

## Shared data types

No struct or class passes between the scripts and the kernel. What they share is text, in four small formats.

**Probe constants**, `src/preempt_config.go`. A harness finds a constant by its exact source line, so the spelling and spacing are part of the interface:

```go
const runPreemptProbe = false
```

```go
const runGoprobeTest = false
```

All constants with the prefix `run` are `false` in the committed tree, and each is a build-time choice, not a boot option. The two constants that describe the design rather than a probe, `src/preempt_config.go:uniprocessorKernel` and `src/preempt_config.go:userspaceSMP`, are `true`. They decide which markers can appear at all: kernel threads run on CPU 0, and with more than one CPU online, processes other than the boot shell are placed on the APs. The full list is in section [2 Build System and Toolchain](2-Build-System-and-Toolchain.md).

**Serial markers.** A marker is a line that a kernel function or a user program prints and a script searches for. `scripts/test_net.sh` counts nine of them, for example:

```bash
PCI=$(grep -c '^PCI: found e1000' "$OUT")
```

```bash
UDPLISTEN=$(grep -cE '(^|^\$ )UDP echo: listening' "$OUT")
```

The second pattern allows for the shell prompt `$ `, which has no newline and can stand before a line printed by a kernel thread. Kernel lines end in CR LF, so patterns for them are not anchored with `$` at the end. Whoever changes a message in `src` or `user/cmd` has to search `scripts` for it.

**The list of gated harnesses**, `scripts/test_smp_release_gate.sh:HARNESSES`:

```bash
HARNESSES=(
    "scripts/test_smp_basic.sh"
    "scripts/test_smp_shell_distribution.sh"
    "scripts/test_smp_shell_smpprobe.sh"
    "scripts/test_smp_shell_preempt.sh"
    "scripts/test_sleeptest_shell.sh"
    "scripts/test_goprobe_shell.sh"
    "scripts/test_preempt_kernel.sh"
    "scripts/test_preempt_user.sh"
)
```

**The gate's summary**, one entry per harness in `tmp/release_gate.json`:

```bash
        printf '    "%s": {"pass": %d, "fail": %d, "rate_percent": %d}' "$h" "$p" "$f" "$rate"
```

`pass` and `fail` add up to `ITERATIONS`. Both are 0 for a harness named in `SKIP_HARNESSES`. The file also holds `iterations`, `threshold_percent` and `overall`. The four repeating scripts in 13.4 write similar files of their own.

## Key design decisions

- **The serial port is the way results come out.** The guest never ends QEMU and reports no status to the host. The script therefore needs a time limit, and a hang shows only as text that never arrives. The same is true of a crash that prints nothing.
- **Probes are compiled in, not selected at boot.** This keeps probe threads such as `src/main.go:kpHog`, which never gives up the CPU, out of a normal kernel. The price is a rebuild per harness run and a source file that is modified while the harness runs.
- **Autorun exists because typing is unreliable.** Comments in `src/preempt_config.go` call `sendkey` flaky with more than one CPU. Probes that only need a program to run use `.autorun.sh`; the scripts that test the keyboard still type.
- **One harness at a time, from the repository root.** Paths are relative almost everywhere. The scripts share `src/preempt_config.go` and `tmp/kernel.iso`, and the network scripts also share host ports. Nothing locks them.
- **Check which kernel is being tested.** Only the 14 scripts that edit the config always build. The other 18 that boot a guest use an existing `tmp/kernel.iso` even if the sources are newer. Run `make iso` after a source change, and also after a probe harness.
- **Repair after SIGKILL is best effort.** Harnesses restore the config in an `EXIT` trap, which SIGKILL skips. `scripts/harness_lib.sh:harness_recover_stale_backup` repairs most of these cases at the start of the next harness; 13.1 lists the exceptions. `git diff src/preempt_config.go` shows whether a flag was left on.

Know these three points before relying on a verdict. All come from reading the code.

- Four of the eight gated harnesses are expected to fail on the committed kernel, so the gate as shipped should report FAIL; see the table of expected results in [13.2](13-QEMU-Test-Harnesses/13.2-SMP-and-Preemption-Harnesses.md).
- Exit status 0 does not always mean PASS: five harnesses and the gate return it for SKIP, and `scripts/test_smp_stability_sample.sh` returns it even when it observed a hang, as [13.1](13-QEMU-Test-Harnesses/13.1-Harness-Conventions-and-the-Release-Gate.md) and [13.2](13-QEMU-Test-Harnesses/13.2-SMP-and-Preemption-Harnesses.md) explain.
- The scripts named after TCP retransmission, flow control and congestion control run one short echo each and do not exercise those features; see [13.5](13-QEMU-Test-Harnesses/13.5-Network-and-TCP-Harnesses.md).

Related sections: [5 Multiprocessor Support](5-Multiprocessor-Support.md) and [6 Kernel Threads](6-Kernel-Threads.md) for what 13.2 tests, [9 Files, Pipes and Console I/O](9-Files-Pipes-and-Console-I-O.md) for the keyboard path, [10 Networking](10-Networking.md) for the stack behind 13.5, and [12 User Programs](12-User-Programs.md) for the shell and the probe programs.

Sources:

- `Makefile`
- `scripts/harness_lib.sh`
- `scripts/test_net.sh`
- `scripts/test_smp_release_gate.sh`
- `src/preempt_config.go`
- `src/main.go`
- `src/net.go`
- `src/udp.go`
- `user/cmd/sh/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
