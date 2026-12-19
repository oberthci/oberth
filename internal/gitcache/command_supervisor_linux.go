package gitcache

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const gitSupervisor = "oberth-git-supervisor"

//nolint:gochecknoinits // The supervisor dispatches before the application or test entry point.
func init() {
	if os.Args[0] != gitSupervisor {
		return
	}
	runtime.LockOSThread()
	status, err := superviseGit(os.Args)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		syscall.Exit(125)
	}
	if status.Signaled() {
		exitFromGitSignal(status.Signal())
	}
	syscall.Exit(status.ExitStatus())
}

func exitFromGitSignal(sig syscall.Signal) {
	// Undo Go's handler so the caller sees a signal in the wait status.
	// In particular Go can discard SIGPIPE and exit normally instead.
	var action [8]uintptr // Zero supplies SIG_DFL and an empty mask to rt_sigaction.
	maskSize := uintptr(8)
	if strings.HasPrefix(runtime.GOARCH, "mips") {
		maskSize = 16
	}
	_, _, _ = unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig), uintptr(unsafe.Pointer(&action)), 0, maskSize, 0, 0)
	_ = unix.PthreadSigmask(unix.SIG_SETMASK, &unix.Sigset_t{}, nil)
	_ = unix.Tgkill(os.Getpid(), unix.Gettid(), sig)
	syscall.Exit(128 + int(sig))
}

func superviseGit(args []string) (syscall.WaitStatus, error) {
	if len(args) < 3 {
		return 0, errors.New("missing supervised command")
	}
	controlFD, err := strconv.Atoi(args[2])
	if err != nil || controlFD < 3 {
		return 0, errors.New("invalid supervisor descriptor")
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return 0, err
	}
	unix.CloseOnExec(controlFD)
	control := os.NewFile(uintptr(controlFD), "git supervisor control")
	defer func() { _ = control.Close() }()
	cmd := &exec.Cmd{Path: args[1], Args: args[3:], Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	for fd := 3; fd < controlFD; fd++ {
		cmd.ExtraFiles = append(cmd.ExtraFiles, os.NewFile(uintptr(fd), "git descriptor"))
	}
	configureOwnedCommand(cmd)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	if err := waitSupervisedGit(cmd, control); err != nil {
		return 0, err
	}
	return cmd.ProcessState.Sys().(syscall.WaitStatus), nil
}

// The unreaped leader pins the group ID until cancellation and cleanup finish.
func waitSupervisedGit(cmd *exec.Cmd, control *os.File) error {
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
	cancelled := make(chan struct{})
	go func() {
		var b [1]byte
		_, _ = control.Read(b[:])
		close(cancelled)
	}()
	var err error
	select {
	case err = <-exited:
	case <-cancelled:
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		err = <-exited
	}
	_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	_ = cmd.Wait() // The caller receives the leader's exit status.
	return errors.Join(err, reapAdoptedGit())
}

func reapAdoptedGit() error {
	for {
		pid, err := unix.Wait4(-1, nil, unix.WNOHANG, nil)
		if pid == 0 && err == nil {
			if err := stopAdoptedGit(); err != nil {
				return err
			}
			_, err = unix.Wait4(-1, nil, 0, nil)
		}
		switch {
		case errors.Is(err, unix.ECHILD):
			return nil
		case err != nil && !errors.Is(err, unix.EINTR):
			return err
		}
	}
}

// A detached child can hold the cache lock or a Git pipe indefinitely.
// Stop only current children and drain any further orphans they leave.
func stopAdoptedGit() error {
	parent := strconv.Itoa(os.Getpid())
	self, err := os.Readlink("/proc/self")
	if err != nil {
		return err
	}
	if self != parent {
		return errors.New("git supervisor proc PID namespace mismatch")
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		stat := string(data)
		fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
		if len(fields) > 1 && fields[1] == parent {
			// Only this supervisor reaps its children, so this PID
			// cannot be reused between the parent check and the kill.
			if err := unix.Kill(pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
				return err
			}
		}
	}
	return nil
}
