/*
 * src/kthread_switch.S -- kernel-thread context switch + trampoline.
 *
 * kschedSwitch(new *KernelThread, old *KernelThread)
 *   %rdi = new, %rsi = old
 *   Saves callee-saved regs + RFLAGS onto the current stack, writes
 *   the resulting RSP into *(old+0) (= old.SavedRSP), loads new.SavedRSP
 *   into RSP, pops regs + RFLAGS, returns into the new context.
 *
 *   SavedRSP doubles as the hand-off flag between CPUs. A yielding or
 *   parking thread is already visible to other CPUs (on a ready queue
 *   or a wait list) when it gets here, so another AP may pop it before
 *   this CPU has left its stack. SavedRSP is therefore 0 from the
 *   moment a thread is switched in until the moment it is saved again,
 *   and a CPU that wants to switch to a thread waits for a non-zero
 *   value. Before publishing it, this CPU also leaves the old thread's
 *   address space: once the thread runs elsewhere it may exit, and
 *   processExit frees and zeroes its PML4. The resumed thread gets its
 *   own CR3 back from kthreadResumeRing3Ctx.
 *
 *   The PerCPU depth counters belong to the thread, which is usually
 *   inside a system call when it gets here. On APs they are saved and
 *   restored with it. Otherwise a thread that moves leaves one AP a
 *   level too high and the other a level too low, and there the preempt
 *   IPI no longer sees that it interrupted a system call. The BSP's
 *   threads never move, so its counters stay as they are.
 *
 * kschedEnter
 *   Trampoline used on the first switch-into a newly-spawned thread.
 *   The initial frame pre-loads %r12 = entry func pointer and %r13 =
 *   arg. kschedEnter marshals them into System V calling convention
 *   (rdi = arg) and tail-calls the entry. If the entry ever returns,
 *   kschedExitNoreturn halts the thread cleanly.
 *
 * kschedEnterAddr
 *   Returns the address of kschedEnter in %rax. Used by kschedSpawn
 *   (src/kthread_lifecycle.go) to build the initial frame.
 *
 * Design: no_goroutine_kernel_design/02_kernel_thread_runtime.md
 *         §"Context-switch register contract".
 */

    .text

    /* ---- kschedSwitch ---- */
    .global kschedSwitch
kschedSwitch:
    .cfi_startproc

    /*
     * Disable interrupts for the duration of the swap so no ISR
     * fires between storing old RSP and loading new RSP. popfq at
     * the bottom restores whatever IF state the NEW thread had.
     */
    pushfq
    cli

    /* Save callee-saved registers. Order (low to high on stack):
     *   RBX, RBP, R12, R13, R14, R15, RFLAGS, RIP. */
    pushq %r15
    pushq %r14
    pushq %r13
    pushq %r12
    pushq %rbp
    pushq %rbx

    /* scripts/test_kthread_handoff.sh assembles this file with
     * KSCHED_HANDOFF_DELAY set. It makes the APs, which steal threads
     * from each other, linger here so that the hand-off race is hit on
     * almost every boot. Not part of a normal build. */
    .ifdef KSCHED_HANDOFF_DELAY
    cmpl $0, %gs:0              /* PerCPU.CPUIndex: 0 = BSP */
    je .Lksched_no_delay
    movl $KSCHED_HANDOFF_DELAY, %ecx
.Lksched_delay:
    decl %ecx
    jnz .Lksched_delay
.Lksched_no_delay:
    .endif

    /* Leave the old thread's address space. The kernel half is mapped
     * the same way in every PML4. Skipped when already on the boot
     * PML4, to keep the TLB. */
    movq $boot_pml4, %rax
    movq %cr3, %rcx
    cmpq %rax, %rcx
    je .Lksched_on_boot_pml4
    movq %rax, %cr3
.Lksched_on_boot_pml4:

    cmpl $0, %gs:0              /* PerCPU.CPUIndex: 0 = BSP */
    je .Lksched_depths_saved
    movl %gs:4, %eax            /* PerCPU.InterruptDepth */
    movl %eax, 16(%rsi)
    movl %gs:44, %eax           /* PerCPU.SyscallDepth */
    movl %eax, 20(%rsi)
.Lksched_depths_saved:

    /* Publish old.SavedRSP (offset 0). From here on another CPU may
     * run the old thread; its stack must not be touched any more. */
    movq %rsp, (%rsi)

    /* Wait until the new thread has been saved, then claim it. */
.Lksched_wait_saved:
    movq (%rdi), %rax
    testq %rax, %rax
    jnz .Lksched_saved
    pause
    jmp .Lksched_wait_saved
.Lksched_saved:
    movq $0, (%rdi)
    movq %rax, %rsp

    cmpl $0, %gs:0
    je .Lksched_depths_loaded
    movl 16(%rdi), %eax
    movl %eax, %gs:4
    movl 20(%rdi), %eax
    movl %eax, %gs:44
.Lksched_depths_loaded:

    /* Restore callee-saved registers from the new thread's stack. */
    popq %rbx
    popq %rbp
    popq %r12
    popq %r13
    popq %r14
    popq %r15

    /* Restore RFLAGS (possibly re-enabling IF). */
    popfq

    /* Return into the new context (pop RIP). */
    ret
    .cfi_endproc

    /* ---- kschedEnter (initial-frame trampoline) ---- */
    .global kschedEnter
kschedEnter:
    .cfi_startproc
    /* Root frame: unwinder stops here. */
    .cfi_undefined rip

    /* %r13 = *KernelThread, baked into the initial frame by
     * kschedSpawn. Hand it to a Go helper that performs the actual
     * call; that keeps the TinyGo func-value ABI on the Go side. */
    movq %r13, %rdi
    callq kschedRunEntry

    /* If the entry ever returns, clean up via a Go-side exit. */
    jmp kschedExitNoreturn

    .cfi_endproc

    /* ---- kschedEnterAddr ---- */
    /* Go helper: returns &kschedEnter in %rax. */
    .global kschedEnterAddr
kschedEnterAddr:
    leaq    kschedEnter(%rip), %rax
    ret

    /* Mark the stack as non-executable. */
    .section .note.GNU-stack,"",@progbits
