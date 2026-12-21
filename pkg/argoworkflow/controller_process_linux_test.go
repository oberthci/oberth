package argoworkflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"golang.org/x/sys/unix"
)

func TestControllerCommandDeadlineKillsDescendants(t *testing.T) {
	if mode := os.Getenv("OBERTH_CONTROLLER_PROCESS_TEST"); mode != "" {
		controllerProcessHelper(t, mode)
		return
	}
	startup, stopStartup := context.WithTimeout(controllerContext(t), 30*time.Second)
	defer stopStartup()
	ctx, cancel := context.WithCancelCause(controllerContext(t))
	defer cancel(nil)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	stop := context.AfterFunc(startup, func() { _ = reader.Close() })
	defer stop()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestControllerCommandDeadlineKillsDescendants$", "-test.timeout=2m")
	command.Env = controllertest.Environment("OBERTH_CONTROLLER_PROCESS_TEST=leader")
	command.ExtraFiles = []*os.File{writer}
	finished := make(chan struct{})
	var commandErr error
	go func() { _, commandErr = controllerOutput(command); close(finished) }()
	defer func() { cancel(nil); <-finished }()
	var parent, child int
	if _, err = fmt.Fscanf(reader, "%d %d\n", &parent, &child); err != nil {
		t.Fatal(err)
	}
	stop()
	fds := pinControllerProcesses(t, []int{parent, child})
	// Both processes are running and their identities are pinned before the deadline.
	deadline, stopDeadline := context.WithTimeout(ctx, 0)
	defer stopDeadline()
	cancel(context.Cause(deadline))
	<-finished
	if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) || commandErr == nil {
		t.Fatal("command did not stop at its deadline")
	}
	controllerProcessesExited(t, fds)
}

func controllerProcessHelper(t *testing.T, mode string) {
	t.Helper()
	ready := os.NewFile(3, "ready")
	defer func() { _ = ready.Close() }()
	if mode == "leader" {
		child := exec.Command(os.Args[0], "-test.run=^TestControllerCommandDeadlineKillsDescendants$", "-test.timeout=2m")
		child.Env = controllertest.Environment("OBERTH_CONTROLLER_PROCESS_TEST=child")
		child.ExtraFiles = []*os.File{ready}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := fmt.Fprintf(ready, "%d %d\n", os.Getppid(), os.Getpid()); err != nil {
			t.Fatal(err)
		}
	}
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	<-timer.C
}

func pinControllerProcesses(t *testing.T, pids []int) []unix.PollFd {
	t.Helper()
	fds := make([]unix.PollFd, 0, len(pids))
	for _, pid := range pids {
		fd, err := unix.PidfdOpen(pid, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = unix.PidfdSendSignal(fd, syscall.SIGKILL, nil, 0)
			_ = unix.Close(fd)
		})
		fds = append(fds, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
	}
	return fds
}

func controllerProcessesExited(t *testing.T, pending []unix.PollFd) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for len(pending) > 0 {
		wait := time.Until(deadline) //nolint:forbidigo // Native pidfd waits use the real test deadline.
		if wait <= 0 {
			t.Fatal("command deadline left a running descendant")
		}
		_, err := unix.Poll(pending, int(wait.Milliseconds())+1)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		remaining := pending[:0]
		for _, fd := range pending {
			if fd.Revents&unix.POLLIN == 0 {
				remaining = append(remaining, fd)
			}
		}
		pending = remaining
	}
}
