# Memory Management

<details>
<summary>Relevant source files</summary>

- [`src/boot.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/boot.S)
- [`src/linker.ld`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/linker.ld)
- [`src/vm.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/vm.go)
- [`src/proc_pml4.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/proc_pml4.go)
- [`src/process.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/process.go)
- [`src/kthread_ring3.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/kthread_ring3.go)
- [`src/main.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/main.go)
- [`src/stubs.S`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/stubs.S)
- [`src/elf.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/elf.go)
- [`src/userspace.go`](https://github.com/ryogrid/gooos/blob/47bacc79e053af4f3f3d748b81c93ac22bc58209/src/userspace.go)

</details>

gooos manages memory in two separate regions. The kernel's own Go objects live in a fixed 4 MiB heap that TinyGo's conservative collector looks after. Everything handed out in whole 4 KiB pages (page tables, process memory, network buffers, the boot stacks of the other CPUs) comes from a page allocator in `src/vm.go` that starts right after the kernel image. Neither region ever takes memory from the other. On top of the page allocator sit the page-table functions, and on top of those the code in `src/proc_pml4.go` that gives each spawned process an address space of its own.

Control enters in three places. `src/boot.S:_start` builds the first page tables before any Go code runs. `src/main.go:main` starts the allocator with `vmInit`. After that, process creation, `sys_sbrk` and process exit call in from [8 Processes and System Calls](8-Processes-and-System-Calls.md). What leaves the section is a physical address, which the kernel can use as a pointer, or a PML4 address, which [6 Kernel Threads](6-Kernel-Threads.md) loads into CR3 each time it resumes a process.

## Components

- [7.1 Page Allocator and Page Mapping](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md): `src/vm.go`. Allocates and frees 4 KiB frames, walks the four page-table levels, and maps or looks up one page at a time.
- [7.2 Per-Process Address Spaces](7-Memory-Management/7.2-Per-Process-Address-Spaces.md): `src/proc_pml4.go` and its callers. Builds a PML4 for a child process, shares the kernel's range with it, switches CR3 and tears the table down at exit.
- [7.3 Heap and Conservative GC](7-Memory-Management/7.3-Heap-and-Conservative-GC.md): the 4 MiB kernel heap, the range of globals that is scanned for pointers, the heap lock and the boot-time demonstration.

## Subsystem diagram

Solid arrows are calls or memory being handed over, dotted arrows are fixed by the linker script.

```mermaid
flowchart TD
    LD["src/linker.ld"] -. "_heap_start, _heap_end" .-> HEAP["Kernel heap: .heap in src/stubs.S"]
    LD -. "_alloc_start" .-> PA["src/vm.go: allocPage, freePage"]
    BOOT["src/boot.S: pml4, pdp, pd"] -->|"0-1 GiB identity map"| MAP["src/vm.go: mapPage, mapPageInto, walkAndGetPaddrIn"]
    MAP -->|"walkOrCreate needs a table"| PA

    GO["Kernel Go code: new, make"] --> RT["TinyGo gc: conservative"]
    RT --> HEAP

    ELF["src/elf.go: elfLoad, boot shell"] --> MAP
    SBRK["src/userspace.go: sysSbrkHandler"] --> MAP
    DEV["src/smp.go, src/e1000.go: device registers"] --> MAP
    BUF["src/netbuf.go, src/e1000.go: DMA buffers"] -->|"allocPagesContig"| PA

    SPAWN["src/process.go: elfSpawn"] --> P4["src/proc_pml4.go: newProcPML4"]
    SPAWN -->|"child.pml4"| MAP
    P4 --> PA
    SPAWN -->|"queued process"| KT["src/kthread_ring3.go: kthreadResumeRing3Ctx"]
    KT -->|"writeCR3(proc.pml4)"| CPU["CR3"]
    EXIT["src/process.go: processExit"] -->|"writeCR3(bootPML4)"| CPU
    EXIT -->|"UserPaddrs"| PA
    EXIT --> F4["src/proc_pml4.go: freeProcPML4"]
    F4 --> PA
```

`elfLoad` and `sysSbrkHandler` also call `allocPage` directly for the frame they are about to map. The diagram leaves these edges out.

## Data flow

### From power-on to a working allocator

1. **Identity map.** `src/boot.S:_start` fills `pd` with 512 entries of 2 MiB each and links `pml4` to `pdp` to `pd`. Physical addresses 0 to 1 GiB are now valid as virtual addresses. The kernel is linked at 1 MiB and runs inside this range.
2. **Heap.** The patched TinyGo runtime sets up its heap between `_heap_start` and `_heap_end` before the kernel's `main` begins. `main` allocates, runs `runtime.GC()` once and logs the counters, all before the page allocator exists.
3. **Page allocator.** `src/vm.go:vmInit` reads `_alloc_start` through `src/stubs.S:allocStartAddr` and sets `nextFreePage`.
4. **Boot table saved.** `src/proc_pml4.go:captureBootPML4` keeps the current CR3 value, the table that every exiting process goes back to.
5. **Self-test.** `main` maps one page at `0x40000000`, writes and reads it, unmaps it, and checks that a freed page is the next one returned.
6. **Devices.** `src/smp.go:smpInit` maps the LAPIC registers at `0xFEE00000`. The network driver maps its own registers in the same way.
7. **Boot shell.** `src/elf.go:elfLoad` maps the shell with plain `mapPage`, so the shell's pages hang below the boot table and its `Process.pml4` stays 0.

### One child process

```mermaid
sequenceDiagram
    participant SH as "Parent system call"
    participant ES as "elfSpawn"
    participant P4 as "proc_pml4.go"
    participant VM as "vm.go"
    participant KT as "ring3WrapperKT"
    participant PX as "processExit"
    SH->>ES: elfSpawn(filename, args, parent)
    ES->>P4: newProcPML4()
    P4->>VM: allocPage() for PML4 and PDP
    P4-->>ES: child.pml4
    ES->>VM: allocPage() and mapPageInto() per user page
    ES->>VM: walkAndGetPaddrIn(), then copy through the physical address
    ES->>KT: kschedSpawnRing3Wrapper(child)
    KT->>KT: kthreadResumeRing3Ctx() loads child.pml4
    KT->>KT: jumpToRing3(proc.EntryPoint, proc.StackTop)
    KT->>PX: sys_exit
    PX->>VM: freePage() for each entry in UserPaddrs
    PX->>PX: writeCR3(bootPML4)
    PX->>P4: freeProcPML4(proc.pml4)
```

1. `src/process.go:elfSpawn` runs in the parent's system call and never loads the child's table. It maps the ELF segments, one argument page and four stack pages with `src/vm.go:mapPageInto`, and records each one with `src/process.go:processRecordPage`.
2. File contents reach the child through the identity map: `src/vm.go:walkAndGetPaddrIn` gives the frame, and the byte is stored at that physical address.
3. `src/kthread_ring3.go:kthreadResumeRing3Ctx` loads the child's table at the first dispatch and after every later resume.
4. `src/userspace.go:sysSbrkHandler` can add pages while the process runs. It uses `mapPage`, because the caller's own table is in CR3 during its system call.
5. `src/process.go:processExit` frees the recorded frames, moves its CPU to the boot table and then calls `src/proc_pml4.go:freeProcPML4`.

## Shared data types

There is no Go type for a page, a page table or an address space. Pages and tables are passed around as `uintptr` physical addresses, and a page-table entry is a `uint64`. The vocabulary shared by the three components is a set of linker symbols, flag bits and plain variables.

### Region boundaries (`src/linker.ld:_heap_start`, `src/linker.ld:_alloc_start`)

```ld
    .heap : ALIGN(4096)
    {
        _heap_start = .;
        *(.heap)
        _heap_end = .;
    }
```

```ld
    .pagetables : ALIGN(4096)
    {
        *(.pagetables)
    }

    . = ALIGN(4096);
    _alloc_start = .;
```

| Physical range | Contents | Managed by |
|---|---|---|
| `0x100000` to `_globals_start` | Multiboot header, code, constants | fixed |
| `_globals_start` to `_globals_end` | `.data` and `.bss`: Go globals, boot stack, kernel thread stacks | fixed, scanned by the collector for pointers |
| `_heap_start` to `_heap_end` | Kernel Go heap, 4 MiB | TinyGo's collector |
| one page | Guard gap | unused |
| `.pagetables` | The boot `pml4`, `pdp` and `pd` | written by `src/boot.S`, extended by `mapPage` |
| from `_alloc_start` upwards | Pages for everything else | `src/vm.go:allocPage` |

The heap size is not in the linker script. It comes from the `.skip 0x400000` of the `.heap` section in `src/stubs.S`.

### Page flags (`src/vm.go:pageSize`, `src/vm.go:pageUser`)

```go
const (
	pageSize    = 4096
	pagePresent = 1 << 0
	pageWrite   = 1 << 1
	pageUser    = 1 << 2 // U/S bit: page accessible from Ring 3
)
```

The caller of a mapping function chooses the flags, and they go into the leaf entry unchanged. If they contain `pageUser`, `src/vm.go:walkOrCreate` also sets that bit on the tables above, since the CPU requires it at every level.

### Allocator state (`src/vm.go:nextFreePage`, `src/vm.go:freeStack`)

```go
var nextFreePage uintptr
```

```go
var (
	freeStack    [freeStackCap]uintptr
	freeStackLen int
)
```

`nextFreePage` only moves up. `freeStack` holds up to 4096 returned pages and is tried first by `allocPage`. No record exists of which pages are in use or who owns them, so each owner has to remember its own.

### Address space of a process (`src/process.go:Process`)

```go
type Process struct {
	// ...
	UserPages   [maxUserPages]uintptr
	UserPaddrs  [maxUserPages]uintptr
	UserPageCnt int
	HeapBreak   uintptr
	HeapLimit   uintptr // sys_sbrk ceiling; HeapBreak + userHeapLimit on init
	// ...
	pml4 uintptr
	// ...
}
```

- `pml4` is the physical address of the top-level table. Zero means that the process has none of its own: the boot shell, or a process already torn down.
- `UserPages[i]` and `UserPaddrs[i]` are the virtual and physical address of the same page. This list, not the page table, is what `processExit` uses to free process memory. It has 512 places (`src/process.go:maxUserPages`).
- `HeapBreak` and `HeapLimit` bound what `sys_sbrk` may add, 2 MiB above the last ELF segment.

### Boot table references (`src/proc_pml4.go:bootPML4`, `src/proc_pml4.go:pml4SharedKernelPDP0`)

```go
var pml4SharedKernelPDP0 uint64
```

```go
var bootPML4 uintptr
```

`pml4SharedKernelPDP0` is the boot PDP's entry 0, address and flags together. `newProcPML4` stores this value in the PDP of every child, so all address spaces reach the same kernel page directory. `bootPML4` is the CR3 value that `processExit` loads before it gives a child's table back.

## Key design decisions

- **Physical equals virtual below 1 GiB.** The allocator zeroes pages, the walk functions read tables, and `elfSpawn` fills a child's memory through physical addresses used as pointers. The same assumption sets the upper limit: a page at or above `0x40000000` cannot be reached this way. The allocator checks neither this limit nor the size of RAM.
- **The kernel half is shared, the user half is private.** A child's PDP gets boot entry 0 (the kernel) and boot entry 3 (the 3-4 GiB range with the LAPIC). User programs are linked at `0x40100000`, under entry 1, which is private. System calls, interrupts and the scheduler therefore run on whatever process table is loaded.
- **Kernel mappings are 2 MiB, all others 4 KiB.** The mapping functions do not split or recognise large pages. They must only be used for addresses outside the first 1 GiB.
- **The resumed thread loads CR3, not the scheduler.** An idle CPU keeps the table of the last process it ran.
- **The boot page tables lie outside the heap and outside the scanned globals.** `src/linker.ld` puts a guard page between `_heap_end` and `.pagetables`, because the collector clears its metadata up to the end of the heap.
- **Kernel heap pointers must stay visible to the collector.** It scans globals, the kernel thread stacks (which are globals) and the current stack. A page from `allocPage` is not scanned, so a heap object referenced only from such a page can be freed.
- **There is no demand paging.** Every page is mapped before it is used. A page fault, in the kernel or in a program, ends in `src/vm.go:handlePageFault`, which prints the address and halts the CPU.
- **One lock per region.** `src/vm.go:pageAllocLock` guards the page allocator, and a lock word in the patched runtime guards the heap. Page tables have no lock: each is changed by one thread at a time.

Three findings from reading the code matter to anyone who relies on this section:

- Each process that exits leaves its PDP, PD and PT pages allocated, because `freeProcPML4` skips the PML4 entry they hang from. See [7.2](7-Memory-Management/7.2-Per-Process-Address-Spaces.md).
- Both locks use `src/stubs.S:spinlockAcquire`, which does not exclude other CPUs after a contended acquire. See [7.1](7-Memory-Management/7.1-Page-Allocator-and-Page-Mapping.md).
- A collection does not stop the other CPUs, so an object that only they refer to at that moment can be missed. See [7.3](7-Memory-Management/7.3-Heap-and-Conservative-GC.md).

Sources:

- `src/boot.S`
- `src/linker.ld`
- `src/vm.go`
- `src/proc_pml4.go`
- `src/process.go`
- `src/kthread_ring3.go`
- `src/main.go`
- `src/stubs.S`
- `src/elf.go`
- `src/userspace.go`

<sub>Generated by deepwiki-with-muse from `gooos` @ `47bacc79e`</sub>
