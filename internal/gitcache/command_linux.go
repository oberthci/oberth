package gitcache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
)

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
	stop := context.AfterFunc(ctx, func() { _ = cancel.Close() })
	defer stop()

	path, args, attr, files := cmd.Path, cmd.Args, cmd.SysProcAttr, cmd.ExtraFiles
	defer func() {
		cmd.Path, cmd.Args, cmd.SysProcAttr, cmd.ExtraFiles = path, args, attr, files
	}()
	cmd.Path = "/proc/self/exe"
	cmd.Args = append([]string{gitSupervisor, path, strconv.Itoa(3 + len(files))}, args...)
	cmd.ExtraFiles = append(slices.Clone(files), control)
	// Closing the control pipe also stops Git if the server exits.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return errors.Join(cmd.Run(), context.Cause(ctx))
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
