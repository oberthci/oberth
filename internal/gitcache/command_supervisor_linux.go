package gitcache

import (
	"errors"
	"fmt"
	"io"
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
const supervisorStartFailure = "git supervisor start: "

//nolint:gochecknoinits // The supervisor dispatches before the application or test entry point.
func init() {
	if os.Args[0] != gitSupervisor {
		return
	}
	runtime.LockOSThread()
	if len(os.Args) < 4 {
		syscall.Exit(125)
	}
	controlFD, err := strconv.Atoi(os.Args[2])
	if err != nil || controlFD < 3 {
		syscall.Exit(125)
	}
	unix.CloseOnExec(controlFD + 1)
	report := os.NewFile(uintptr(controlFD+1), "git supervisor result")
	gitStatus, err := superviseGit(os.Args, controlFD)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
	}
	status := supervisorExitStatus(report, gitStatus, err)
	_ = report.Close()
	if status.Signaled() {
		exitFromGitSignal(status.Signal())
	}
	syscall.Exit(status.ExitStatus())
}

// Deliver cleanup errors separately so the process still exits with Git's status.
func supervisorExitStatus(report io.Writer, status *syscall.WaitStatus, err error) syscall.WaitStatus {
	if err != nil {
		prefix := "git supervisor cleanup: "
		if status == nil {
			prefix = supervisorStartFailure
		}
		_, _ = fmt.Fprintf(report, "%s%v", prefix, err)
	}
	if status == nil {
		return 125 << 8
	}
	return *status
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

func superviseGit(args []string, controlFD int) (*syscall.WaitStatus, error) {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return nil, err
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
		return nil, err
	}
	return waitSupervisedGit(cmd, control, reapAdoptedGit)
}

// The unreaped leader pins the group ID until cancellation and cleanup finish.
func waitSupervisedGit(cmd *exec.Cmd, control *os.File, reap func() error) (*syscall.WaitStatus, error) {
	exited := gitExited(cmd)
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
	waitErr := cmd.Wait()
	err = errors.Join(err, reap())
	if cmd.ProcessState == nil {
		return nil, errors.Join(err, waitErr)
	}
	status := cmd.ProcessState.Sys().(syscall.WaitStatus)
	return &status, err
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
