// Copyright 2026 Marc-Antoine Ruel. All rights reserved.
// Use of this source code is governed under the Apache License, Version 2.0
// that can be found in the LICENSE file.

// Hold goroutines in system calls on other threads and send SIGQUIT to the main goroutine's thread.

package main

import (
	"bytes"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// panicSigquit holds one goroutine in a system call that the scheduler sees,
// so that it is in state "syscall", and one in a system call that it does
// not see, so that it stays "running" on its thread, then sends SIGQUIT to
// the thread of the main goroutine. With GOTRACEBACK=crash, that thread
// prints every goroutine and relays the signal to the other threads, which
// each print the goroutine that they run.
//
// The dump has the same goroutines and threads in every run. With one P at
// startup, each goroutine has the same ID. The main goroutine waits for the
// readers without a system call that the scheduler sees, so that no P is
// handed off and no other thread starts.
func panicSigquit() {
	rerunWith("GOMAXPROCS=1")
	// In about one run in fifty, a system call of main.main hands the P of
	// the main goroutine to another thread, which then runs it. Start over
	// until it runs on the main thread, so that every run has the same threads.
	if syscall.Gettid() != syscall.Getpid() {
		exe, err := os.Executable()
		if err != nil {
			panic(err)
		}
		panic(syscall.Exec(exe, os.Args, os.Environ())) // #nosec G702 -- re-executes this binary without a shell.
	}
	var p [2]int
	if err := syscall.Pipe(p[:]); err != nil {
		panic(err)
	}
	var blocked, running atomic.Int64
	go readBlocked(p[0], &blocked)
	// With one P, the reader runs when this goroutine yields; the scheduler
	// starts a thread for this goroutine when the reader enters its system
	// call.
	for blocked.Load() == 0 {
		runtime.Gosched()
	}
	waitAsleep(blocked.Load())
	// The second reader keeps the second P.
	runtime.GOMAXPROCS(2)
	go readRunning(p[0], &running)
	for running.Load() == 0 {
	}
	waitAsleep(running.Load())
	if err := syscall.Tgkill(syscall.Getpid(), syscall.Gettid(), syscall.SIGQUIT); err != nil {
		panic(err)
	}
}

// readBlocked stores the ID of its thread in tid, then reads fd.
func readBlocked(fd int, tid *atomic.Int64) {
	tid.Store(int64(syscall.Gettid()))
	var b [1]byte
	_, _ = syscall.Read(fd, b[:])
}

// readRunning stores the ID of its thread in tid, then reads fd without
// telling the scheduler. The read is in assembly, where the runtime cannot
// preempt the goroutine.
func readRunning(fd int, tid *atomic.Int64) {
	tid.Store(int64(syscall.Gettid()))
	var b [1]byte
	_, _, _ = syscall.RawSyscall(syscall.SYS_READ, uintptr(fd), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b))) // #nosec G103 -- The kernel writes the byte read into b.
}

// waitAsleep spins until the thread tid sleeps, as /proc reports it. It
// makes system calls that the scheduler does not see.
func waitAsleep(tid int64) {
	path, err := syscall.BytePtrFromString("/proc/self/task/" + strconv.FormatInt(tid, 10) + "/stat")
	if err != nil {
		panic(err)
	}
	dir := unix.AT_FDCWD
	fd, _, errno := syscall.RawSyscall6(syscall.SYS_OPENAT, uintptr(dir), uintptr(unsafe.Pointer(path)), syscall.O_RDONLY|syscall.O_CLOEXEC, 0, 0, 0) // #nosec G103 -- The kernel reads the path.
	if errno != 0 {
		panic(errno)
	}
	// The file is "<tid> (<name>) <state> ...".
	var b [512]byte
	for {
		n, _, errno := syscall.RawSyscall6(syscall.SYS_PREAD64, fd, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0, 0, 0) // #nosec G103 -- The kernel writes the file into b.
		if errno != 0 {
			panic(errno)
		}
		s := b[:n]
		if i := bytes.LastIndexByte(s, ')'); i >= 0 && i+2 < len(s) && s[i+2] == 'S' {
			break
		}
	}
	if _, _, errno := syscall.RawSyscall(syscall.SYS_CLOSE, fd, 0, 0); errno != 0 {
		panic(errno)
	}
}
