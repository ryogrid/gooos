// src/pipe.go — kernel pipe object.
//
// Each pipe connects two independent Ring-3 processes, which may run on
// different CPUs. The reader parks its kernel thread while the pipe is
// empty and the writer parks while it is full. A Go channel cannot do
// this: under scheduler=none a blocking channel operation panics with
// "scheduler is disabled".
//
// See impldoc/shell_io_pipes.md §3.

package main

const pipeBufBytes = 4096

// pipe holds the state shared by a pipeReader and a pipeWriter. Close
// semantics are refcounted: every fd slot that holds an end counts as
// one ref on rdRefs / wrRefs. Dup2 and fd inheritance bump the count
// (fdAddRef), Close drops it. The reader sees EOF once wrRefs is zero
// and the buffer is drained; the writer sees EPIPE once rdRefs is zero.
// Without refcounting, the shell's Close of its own pipe end would cut
// off the child that just inherited it.
//
// lock guards every field. It sits at rank 13 and is dropped before
// kschedWake.
type pipe struct {
	lock    Spinlock
	buf     []byte // ring of pipeBufBytes
	head    int    // next byte to read
	count   int    // bytes in buf
	rdRefs  int
	wrRefs  int
	readers *KernelThread // parked until count > 0 or wrRefs == 0
	writers *KernelThread // parked until count < len(buf) or rdRefs == 0
}

type pipeReader struct{ p *pipe }
type pipeWriter struct{ p *pipe }

// newPipe returns the two ends of a new pipe. Each end starts with a
// refcount of 1, for the fd slot that the caller installs it in.
func newPipe() (*pipeReader, *pipeWriter) {
	p := &pipe{buf: make([]byte, pipeBufBytes), rdRefs: 1, wrRefs: 1}
	return &pipeReader{p: p}, &pipeWriter{p: p}
}

// park puts the calling kernel thread on list and sleeps until pipeWake.
// Called with p.lock held, returns with it released; the caller then
// takes the lock again and re-checks its condition. Pipes are only read
// and written from system calls, which always run on a kernel thread.
func (p *pipe) park(list **KernelThread, flags uintptr) {
	me := kschedRunning[cpuID()]
	me.WakeLink = *list
	*list = me
	kschedPark(&p.lock)
	restoreFlags(flags)
}

// pipeWake wakes every thread on a list that was detached from the pipe
// under its lock.
func pipeWake(list *KernelThread) {
	for list != nil {
		next := list.WakeLink
		list.WakeLink = nil
		kschedWake(list)
		list = next
	}
}

// --- writer ---

func (w *pipeWriter) Read([]byte) (int, fdErr) { return 0, fdErrBad }

// Write blocks until all of buf is in the pipe, or returns fdErrPipe
// with the number of bytes written once no reader is left.
func (w *pipeWriter) Write(buf []byte) (int, fdErr) {
	p := w.p
	n := 0
	for n < len(buf) {
		flags := p.lock.Acquire()
		if p.rdRefs == 0 {
			p.lock.Release(flags)
			return n, fdErrPipe
		}
		if p.count == len(p.buf) {
			p.park(&p.writers, flags)
			continue
		}
		for n < len(buf) && p.count < len(p.buf) {
			p.buf[(p.head+p.count)%len(p.buf)] = buf[n]
			p.count++
			n++
		}
		readers := p.readers
		p.readers = nil
		p.lock.Release(flags)
		pipeWake(readers)
	}
	return n, fdErrOK
}

// Close drops one writer reference. Dropping the last one wakes the
// readers so that they see EOF.
func (w *pipeWriter) Close() fdErr {
	p := w.p
	flags := p.lock.Acquire()
	var readers *KernelThread
	if p.wrRefs > 0 {
		p.wrRefs--
		if p.wrRefs == 0 {
			readers = p.readers
			p.readers = nil
		}
	}
	p.lock.Release(flags)
	pipeWake(readers)
	return fdErrOK
}

// --- reader ---

func (r *pipeReader) Write([]byte) (int, fdErr) { return 0, fdErrBad }

// Read blocks until the pipe holds at least one byte, then returns what
// is there, up to len(buf). It returns fdErrEOF once the pipe is empty
// and no writer is left.
func (r *pipeReader) Read(buf []byte) (int, fdErr) {
	p := r.p
	if len(buf) == 0 {
		return 0, fdErrOK
	}
	for {
		flags := p.lock.Acquire()
		if p.count > 0 {
			n := 0
			for n < len(buf) && p.count > 0 {
				buf[n] = p.buf[p.head]
				p.head = (p.head + 1) % len(p.buf)
				p.count--
				n++
			}
			writers := p.writers
			p.writers = nil
			p.lock.Release(flags)
			pipeWake(writers)
			return n, fdErrOK
		}
		if p.wrRefs == 0 {
			p.lock.Release(flags)
			return 0, fdErrEOF
		}
		p.park(&p.readers, flags)
	}
}

// Close drops one reader reference. Dropping the last one wakes the
// writers so that they see EPIPE.
func (r *pipeReader) Close() fdErr {
	p := r.p
	flags := p.lock.Acquire()
	var writers *KernelThread
	if p.rdRefs > 0 {
		p.rdRefs--
		if p.rdRefs == 0 {
			writers = p.writers
			p.writers = nil
		}
	}
	p.lock.Release(flags)
	pipeWake(writers)
	return fdErrOK
}

// pipeWriterAddRef / pipeReaderAddRef bump the refcount when a
// FileDesc is copied into another fd slot (dup2) or inherited by a
// child process (shallow copy of Process.fds). Called from the fd-table
// helpers.
func pipeWriterAddRef(w *pipeWriter) {
	flags := w.p.lock.Acquire()
	w.p.wrRefs++
	w.p.lock.Release(flags)
}

func pipeReaderAddRef(r *pipeReader) {
	flags := r.p.lock.Acquire()
	r.p.rdRefs++
	r.p.lock.Release(flags)
}
