package main

import (
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestComposedGitDoesNotAdoptUnrelatedOrphans(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	cancel, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.enrollJoined(t)
	f.bindClient(t)
	if output, err := f.pushResult(t, "refs/heads/probe"); err != nil {
		t.Fatal(output, err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var child unix.Siginfo
	err := unix.Waitid(unix.P_ALL, 0, &child, unix.WEXITED|unix.WNOWAIT|unix.WNOHANG, nil)
	if err != nil && !errors.Is(err, unix.ECHILD) {
		t.Fatal(err)
	}
	if child.Signo != 0 {
		t.Fatal("composed Git left a zombie child")
	}

	var subreaper int32
	_, _, errno := unix.Syscall6(unix.SYS_PRCTL, unix.PR_GET_CHILD_SUBREAPER, uintptr(unsafe.Pointer(&subreaper)), 0, 0, 0, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	if subreaper != 0 {
		t.Fatal("composed server enabled orphan adoption for the test process")
	}
}
