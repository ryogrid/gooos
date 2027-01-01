/*
 * scripts/spinlock_contention.c -- host-side test for the spinlock in
 * src/stubs.S. Linked against the real, unmodified spinlockAcquire /
 * spinlockRelease by scripts/test_spinlock_contention.sh.
 *
 * Threads stand in for CPUs. Each one points its GS base at its own
 * fake per-CPU block, because the primitives update %gs:48
 * (PreemptDisable).
 *
 * Exit status: 0 = all checks passed, 1 = a check failed.
 */
#define _GNU_SOURCE
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/syscall.h>
#include <unistd.h>

#define ARCH_SET_GS 0x1001
#define PREEMPT_DISABLE_OFF 48
#define HANDOFF_ROUNDS 50
#define STRESS_ITERS 1000000
#define MAX_THREADS 4

extern void spinlockAcquire(uint32_t *lock);
extern void spinlockRelease(uint32_t *lock);

static uint32_t lock_word __attribute__((aligned(64)));

static uint32_t *percpu_init(void)
{
    uint32_t *block = aligned_alloc(64, 256);
    if (block == NULL)
        abort();
    for (int i = 0; i < 64; i++)
        block[i] = 0;
    if (syscall(SYS_arch_prctl, ARCH_SET_GS, block) != 0) {
        perror("arch_prctl(ARCH_SET_GS)");
        exit(1);
    }
    return block;
}

/* ---- Check 1: a CPU that had to wait must own the lock on return ---- */

static int waiter_started;
static uint32_t word_seen_by_waiter;

static void *waiter(void *arg)
{
    (void)arg;
    percpu_init();
    __atomic_store_n(&waiter_started, 1, __ATOMIC_SEQ_CST);
    spinlockAcquire(&lock_word);
    word_seen_by_waiter = __atomic_load_n(&lock_word, __ATOMIC_SEQ_CST);
    spinlockRelease(&lock_word);
    return NULL;
}

static int check_handoff(void)
{
    int bad = 0;

    for (int i = 0; i < HANDOFF_ROUNDS; i++) {
        pthread_t t;
        waiter_started = 0;
        spinlockAcquire(&lock_word);
        if (pthread_create(&t, NULL, waiter, NULL) != 0)
            abort();
        while (!__atomic_load_n(&waiter_started, __ATOMIC_SEQ_CST))
            usleep(100);
        usleep(2000); /* let the waiter reach the spin loop */
        spinlockRelease(&lock_word);
        pthread_join(t, NULL);
        if (word_seen_by_waiter != 1)
            bad++;
    }
    printf("handoff: lock word was not 1 after a contended acquire "
           "in %d of %d rounds\n", bad, HANDOFF_ROUNDS);
    return bad;
}

/* ---- Check 2: mutual exclusion under load -------------------------- */

static volatile uint64_t counter; /* protected by lock_word */
static int inside;                /* threads in the critical section */
static uint64_t overlaps;
static uint64_t preempt_imbalance;
static pthread_barrier_t start;

static void *stress(void *arg)
{
    uint32_t *block = percpu_init();
    (void)arg;
    pthread_barrier_wait(&start);
    for (int i = 0; i < STRESS_ITERS; i++) {
        spinlockAcquire(&lock_word);
        if (__atomic_fetch_add(&inside, 1, __ATOMIC_SEQ_CST) != 0)
            __atomic_fetch_add(&overlaps, 1, __ATOMIC_SEQ_CST);
        counter = counter + 1;
        __atomic_fetch_sub(&inside, 1, __ATOMIC_SEQ_CST);
        spinlockRelease(&lock_word);
    }
    if (block[PREEMPT_DISABLE_OFF / 4] != 0)
        __atomic_fetch_add(&preempt_imbalance, 1, __ATOMIC_SEQ_CST);
    return NULL;
}

static int check_stress(int nthreads)
{
    pthread_t t[MAX_THREADS];
    uint64_t want = (uint64_t)nthreads * STRESS_ITERS;

    pthread_barrier_init(&start, NULL, (unsigned)nthreads);
    for (int i = 0; i < nthreads; i++)
        if (pthread_create(&t[i], NULL, stress, NULL) != 0)
            abort();
    for (int i = 0; i < nthreads; i++)
        pthread_join(t[i], NULL);

    printf("stress: threads=%d counter=%llu want=%llu lost=%llu "
           "overlaps=%llu preempt_imbalance=%llu\n",
           nthreads, (unsigned long long)counter, (unsigned long long)want,
           (unsigned long long)(want - counter),
           (unsigned long long)overlaps,
           (unsigned long long)preempt_imbalance);
    return counter != want || overlaps != 0 || preempt_imbalance != 0;
}

int main(void)
{
    long ncpu = sysconf(_SC_NPROCESSORS_ONLN);
    int nthreads = ncpu < 2 ? 2 : ncpu > MAX_THREADS ? MAX_THREADS : (int)ncpu;
    int failed = 0;

    percpu_init();
    failed |= check_handoff() != 0;
    failed |= check_stress(nthreads) != 0;
    return failed;
}
