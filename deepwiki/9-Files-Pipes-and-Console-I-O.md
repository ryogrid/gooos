# Files, Pipes and Console I/O

<details>
<summary>Relevant source files</summary>

- [`src/fd.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/fd.go)
- [`src/fs.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/fs.go)
- [`src/pipe.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/pipe.go)
- [`src/keyboard.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/keyboard.go)
- [`src/keyboard_irq.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/keyboard_irq.go)
- [`src/serial.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/serial.go)
- [`src/vga.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/vga.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)
- [`src/process.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/process.go)
- [`src/target.json`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/target.json)
- [`user/gooos/io.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/gooos/io.go)
- [`user/cmd/sh/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/sh/main.go)
- [`user/cmd/cat/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/user/cmd/cat/main.go)

</details>

This section covers everything a gooos process can read from or write to, apart from the network protocols: files, pipes, the keyboard, the screen and the serial port. The centre is `src/fd.go`. Each process has 16 descriptor slots, and each slot holds a value of the Go interface `FileDesc`. The calls `sys_read` and `sys_write` look up the slot and call `Read` or `Write` on it, so a program such as `cat` uses the same calls whether its output goes to the screen, to a file or to another process. Behind the interface sit an in-memory file system (`src/fs.go`), pipes (`src/pipe.go`) and two console types that use the keyboard ring, the VGA text buffer and COM1. Sockets fill the same slots but belong to [10 Networking](10-Networking.md).

Data enters in three ways: key presses through IRQ 1, bytes that user programs pass to a system call, and the program images that `src/main.go:main` copies into the file system at boot. It leaves through memory writes at `0xB8000`, port writes to COM1, or a copy back into a user buffer. After boot, almost all of this code runs inside a system call. The exceptions are the `fsTask` thread, which executes queued file requests, and the interrupt side of the keyboard, which only fills a ring and wakes nobody. Nothing here is stored on a disk, so all files are gone after a reboot.

## Components

- [9.1 In-Memory File System](9-Files-Pipes-and-Console-I-O/9.1-In-Memory-File-System.md): 32 slots of 256 KiB in one global array, a flat namespace, and the `fsTask` kernel thread that serves whole-file requests.
- [9.2 File Descriptors](9-Files-Pipes-and-Console-I-O/9.2-File-Descriptors.md): the `FileDesc` interface, the per-process table, open modes, `dup2`, inheritance by child processes and the foreground rule for the keyboard.
- [9.3 Pipes](9-Files-Pipes-and-Console-I-O/9.3-Pipes.md): a 4096-byte Go channel with a counted read end and a counted write end, and how the shell builds `a | b` from it.
- [9.4 Keyboard Input](9-Files-Pipes-and-Console-I-O/9.4-Keyboard-Input.md): scancode decoding, the lock-free 64-entry event ring, the polling fallback and the blocking reader.
- [9.5 VGA and Serial Output](9-Files-Pipes-and-Console-I-O/9.5-VGA-and-Serial-Output.md): the scrolling 80×25 console, the direct-screen system calls, the UART driver and its lock.

## Subsystem diagram

```mermaid
flowchart TD
    UIO["user/gooos/io.go: Read, Write, Open, Dup2, Pipe"] --> SYS["src/userspace.go: system call handlers"]
    UFS["user/gooos/fs.go: ReadFile, WriteFile, ListDir"] --> SYS
    SYS -->|"sys_read, sys_write, sys_open, sys_dup2"| FD["src/fd.go: Process.fds, FileDesc"]
    SYS -->|"sys_fs_read, sys_fs_write, sys_fs_list"| Q["src/kthread_queue.go: fsReqQueue"]
    PROC["src/process.go: elfSpawn, processExit"] -->|"copy or close the table"| FD
    PROC -->|"load program image"| Q
    Q -->|"fsTask"| FS["src/fs.go: fs.files"]
    FD -->|"fileFd, direct calls"| FS
    FD -->|"pipeReader, pipeWriter"| PIPE["src/pipe.go: pipe.ch"]
    FD -->|"socketFd"| SOCK["src/netsock.go"]
    FD -->|"consoleStdin"| RING["src/keyboard_irq.go: gooosKbdRing"]
    SYS -->|"sys_read_key"| RING
    KBD["src/keyboard.go: handleKeyboard, IRQ 1"] -->|"keyboardIRQSend"| RING
    FD -->|"consoleStdout and echo"| SER["src/serial.go: COM1"]
    FD -->|"stdout and echo"| VGA["src/vga.go: text console"]
    SYS -->|"sys_vga_clear"| VGA
    MAIN["src/main.go: main"] -->|"boot files"| FS
    MAIN -->|"boot log"| SER
```

Arrows show who calls whom. The label on an arrow names the calls or types involved. Data that is read flows back along the same arrow.

## Data flow

The command `cat hello.txt > out.txt`, typed at the shell prompt, passes through every component except pipes.

```mermaid
sequenceDiagram
    participant K as "keyboard.go and ring"
    participant SH as "sh.elf"
    participant FD as "fd.go and handlers"
    participant P as "process.go"
    participant T as "fsTask"
    participant FS as "fs.files"
    participant C as "cat.elf"
    SH->>FD: sys_read(0), consoleStdin.Read
    K-->>FD: key events, each character echoed
    FD-->>SH: line, without the newline
    SH->>FD: Dup2(0, 10), Dup2(1, 11)
    SH->>FD: Open("out.txt", OpenWrite)
    FD->>FS: fsCreate or fsTruncate, direct
    SH->>FD: Dup2(fd, 1), Close(fd)
    SH->>P: Exec("cat.elf"), elfSpawn
    P->>T: fsSendRead("cat.elf")
    T-->>P: copy of the ELF image
    P->>C: child with a copy of all 16 slots
    P->>P: processWait, foreground = child
    C->>T: ReadFile("hello.txt"), sys_fs_read
    T-->>C: file content
    C->>FD: Print, sys_write(1), fileFd.Write
    FD->>FS: fsAppend, direct
    C->>P: exit, processExit, procCloseAll
    P-->>SH: exit code, foreground = shell
    SH->>FD: restoreStdio, Dup2(10, 0), Dup2(11, 1)
```

1. **Input.** `src/keyboard.go:handleKeyboard` runs on CPU 0, reads a scancode, and `processKeyboardScancode` turns a key press into one 32-bit event in the ring. The shell is blocked in `sys_read`. `src/keyboard_irq.go:keyboardReadEventBlocking` looks at the ring, parks for one timer tick if it is empty, and looks again.
2. **Line editing.** `src/fd.go:readKeyboardLine` collects characters until Enter, handles Backspace and echoes to VGA and serial. The shell gets a complete line, never single keys. A program that needs keys, such as the editor, calls `sys_read_key` instead.
3. **Redirection.** The kernel knows nothing about `>`. `user/cmd/sh/main.go:executeCmdLine` saves its stdio in slots 10 and 11, opens `out.txt` and moves it to slot 1. `src/fd.go:openFileFd` creates or empties the file at this point, before `cat` exists.
4. **Program start.** `src/process.go:elfSpawn` reads `cat.elf` from the same file system through `fsTask`, then copies the parent's slots into the child. Slot 1 of the child is therefore the open `out.txt`. While the shell waits in `src/process.go:processWait`, the child owns the keyboard.
5. **Whole-file read.** `user/cmd/cat/main.go:main` has a file name, so it calls `ReadFile`. The request goes through the queue to `fsTask`, which runs on CPU 0. Without a file name, `cat` reads descriptor 0 instead.
6. **Write.** `src/userspace.go:sysWriteHandler` cuts the length to 4096 bytes and hands it on in pieces of at most 256. The slot holds a `*fileFd`, so each piece ends in `fsAppend`. Without the redirection the same call would reach `src/fd.go:consoleStdout`, which writes the piece to the screen and then, under `serialLock`, to COM1.
7. **End.** `src/process.go:processExit` closes every slot of the child. For files and the console this does nothing. For a pipe it drops a reference, and that is how the reader of a pipeline sees end-of-file. The shell then restores its own slots and prints the next prompt.

With `a | b`, the shell calls `Pipe()` before step 3, puts the write end into slot 1 for the first child and the read end into slot 0 for the second, and closes its own copies. See [9.3 Pipes](9-Files-Pipes-and-Console-I-O/9.3-Pipes.md).

## Shared data types

### `src/fd.go:FileDesc` and `src/fd.go:fdErr`

```go
type FileDesc interface {
	Read(buf []byte) (int, fdErr)
	Write(buf []byte) (int, fdErr)
	Close() fdErr
}
```

```go
type fdErr uint64

const (
	fdErrOK   fdErr = 0
	fdErrEOF  fdErr = 1
	fdErrPipe fdErr = 2
	fdErrBad  fdErr = 3
)
```

`buf` is always kernel memory, because the handlers copy to and from the user buffer themselves. `src/fd.go:sysFail` returns an error to user space as a negative number. `sysReadHandler` treats `fdErrEOF` as a successful read of 0 bytes, so a program sees 0 at the end of a file, a pipe or a stdin that it may not read.

The table that holds these values is one field of `src/process.go:Process`:

```go
	fds [procMaxFDs]FileDesc
```

`procMaxFDs` is 16. `nil` means a closed slot. Copying a slot copies a reference, so parent and child, or two slots after `dup2`, share one object.

### The objects behind a slot

```go
type consoleStdin struct{}
type consoleStdout struct{ toVGA bool }
```

```go
type fileFd struct {
	name   string
	offset int
	mode   fileMode
}
```

```go
type pipe struct {
	ch       chan byte // buffered, capacity pipeBufBytes
	rdClosed bool
	wrClosed bool
	rdRefs   int
	wrRefs   int
}

type pipeReader struct{ p *pipe }
type pipeWriter struct{ p *pipe }
```

- `consoleStdout.toVGA` is true for stdout and false for stderr.
- `fileFd.name` is the only link to the file. Every operation searches the file system by name again. `offset` is the read position; writes always go to the end of the file.
- `pipe.rdRefs` and `pipe.wrRefs` count the slots, in all processes, that hold each end. Pipes are the only backend that `src/fd.go:fdAddRef` counts.

### `src/fs.go:FileEntry` and `src/fs.go:fsRequest`

```go
type FileEntry struct {
	name string
	data [maxFileData]byte
	size int
	used bool
}
```

```go
type fsRequest struct {
	op   fsOp
	name string
	data []byte
	resp *fsResponse
	ev   KEvent
}
```

A `FileEntry` takes its full 256 KiB whatever the file's size. An `fsRequest` carries one operation to `fsTask`. The caller waits on `ev`, which is part of the request, and then reads `resp`.

### The keyboard event

The ring holds plain `uint32` values, packed in `src/keyboard.go:processKeyboardScancode`:

```go
	event := uint32(scancode) | uint32(ascii)<<8 | uint32(mods)<<16 | uint32(flags)<<24
```

Line input uses the lower two bytes. `sys_read_key` gives all four to the program.

## Key design decisions

- **One interface, two bypasses.** Redirection affects only calls that go through the table. The `sys_fs_*` calls take a file name, and `sys_read_key` and the `sys_vga_*` calls reach the device directly, so none of them can be redirected.
- **Files have two access paths.** `sys_fs_*` and program loading are queued to `fsTask` and run one at a time. Descriptor operations call the array functions directly on the caller's CPU, without a lock. Two processes that change files at the same time are therefore not protected from each other, although a comment in `src/fs.go` says all access is serialized ([9.1](9-Files-Pipes-and-Console-I-O/9.1-In-Memory-File-System.md#edge-cases-and-invariants)).
- **Pipes still wait on Go channels.** `src/target.json` builds the kernel with `"scheduler": "none"`, and comments elsewhere in the kernel say that channel operations which have to wait fail there. A pipe works as intended only while neither side has to wait; the outcome in the other case was not tested ([9.3](9-Files-Pipes-and-Console-I-O/9.3-Pipes.md#when-a-channel-operation-has-to-wait)).
- **The screen has no working lock.** `src/vga.go:vgaLock` is declared but never acquired, while processes print from several CPUs. Serial output does take a lock, `serialLock` ([9.5](9-Files-Pipes-and-Console-I-O/9.5-VGA-and-Serial-Output.md#edge-cases-and-invariants)).
- **One keyboard, one owner.** `src/process.go:foregroundProc` names the process that may read. The boot shell starts as the owner, and `processWait` lends the keyboard to the child it waits for. Any other process gets end-of-file from console stdin.
- **Children inherit everything except sockets.** There is no close-on-exec flag. A child also receives the shell's saved slots and any pipe ends that are still open.
- **Input is the PS/2 keyboard only.** COM1 is used for output. Text sent to the serial port is never read.
- **The serial log is the lasting record.** Unless redirected, both stdout and stderr go to COM1. Stderr does not appear on the screen, and the shell clears the screen when it starts.
- **Small fixed limits.** 32 files, 256 KiB per file, 16 descriptors, 4096 bytes per `sys_write`, 256 bytes per `sys_read`, 128 characters per input line.

## Related sections

- [4 Interrupts, Timers and CPU Protection](4-Interrupts-Timers-and-CPU-Protection.md) for the delivery of IRQ 1
- [6 Kernel Threads](6-Kernel-Threads.md) for `KEvent`, timed parking and the queue that carries file requests
- [8 Processes and System Calls](8-Processes-and-System-Calls.md) for system call entry, spawn, wait and exit
- [11 Userspace Runtime and SDK](11-Userspace-Runtime-and-SDK.md) for the wrappers in `user/gooos`
- [12 User Programs](12-User-Programs.md) for the shell, `cat`, `wc` and the editor

Sources:

- `src/fd.go`
- `src/fs.go`
- `src/pipe.go`
- `src/keyboard.go`
- `src/keyboard_irq.go`
- `src/serial.go`
- `src/vga.go`
- `src/userspace.go`
- `src/process.go`
- `src/target.json`
- `user/gooos/io.go`
- `user/cmd/sh/main.go`
- `user/cmd/cat/main.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
