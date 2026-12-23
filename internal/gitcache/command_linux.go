package gitcache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// The unreaped leader pins the group ID until cancellation and cleanup finish.
func runDirectGit(ctx context.Context, cmd *exec.Cmd) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := gitExited(cmd)
	var cause error
	select {
	case cause = <-exited:
	case <-ctx.Done():
		cause = context.Cause(ctx)
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		cause = errors.Join(cause, <-exited)
	}
	_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	return errors.Join(cause, cmd.Wait(), reapGroup(cmd.Process.Pid))
}

// When the server is PID 1 it can inherit a killed command's children even
// without enabling the subreaper flag. Drain only the command's own group.
func reapGroup(group int) error {
	for {
		var status syscall.WaitStatus
		_, err := syscall.Wait4(-group, &status, 0, nil)
		if errors.Is(err, syscall.ECHILD) {
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
	}
}

func gitExited(cmd *exec.Cmd) <-chan error {
	exited := make(chan error, 1)
	go func() {
		var info unix.Siginfo
		for {
			err := unix.Waitid(unix.P_PID, cmd.Process.Pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
			if !errors.Is(err, unix.EINTR) {
				exited <- err
				return
			}
		}
	}()
	return exited
}

// Keep orphan adoption inside the supervisor so it cannot collect children
// that another caller in the server must wait for.
func runOwned(ctx context.Context, cmd *exec.Cmd) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if cmd.Err != nil {
		return cmd.Err
	}
	control, cancel, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = control.Close(); _ = cancel.Close() }()
	result, report, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = result.Close(); _ = report.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = cancel.Close() })
	defer stop()

	path, args, attr, files := cmd.Path, cmd.Args, cmd.SysProcAttr, cmd.ExtraFiles
	defer func() {
		cmd.Path, cmd.Args, cmd.SysProcAttr, cmd.ExtraFiles = path, args, attr, files
	}()
	cmd.Path = "/proc/self/exe"
	cmd.Args = append([]string{gitSupervisor, path, strconv.Itoa(3 + len(files))}, args...)
	cmd.ExtraFiles = append(slices.Clone(files), control, report)
	// Closing the control pipe also stops Git if the server exits.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = report.Close()
	failure, readErr := io.ReadAll(result)
	return errors.Join(supervisorFailure(cmd.Wait(), string(failure)), readErr, context.Cause(ctx))
}

func supervisorFailure(waitErr error, failure string) error {
	if failure == "" {
		return waitErr
	}
	if strings.HasPrefix(failure, supervisorStartFailure) {
		// An error before Git starts has no Git exit status.
		return &gitSupervisorError{failure}
	}
	return errors.Join(waitErr, &gitSupervisorError{failure})
}

func configureOwnedCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
func claimRoot(file *os.File) error {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		detail := fmt.Errorf("source cache is already owned by another server process: %w", err)
		return unavailable("open source cache", detail)
	}
	return nil
}

func releaseRoot(file *os.File) error {
	// All cache workers have joined. An unrelated concurrent fork can still
	// hold a CLOEXEC duplicate until exec; closing only our descriptor would
	// leave that duplicate owning the root across an orderly restart.
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return errors.Join(err, file.Close())
}
