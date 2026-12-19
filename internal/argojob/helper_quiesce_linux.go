package argojob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The wrapper runs in main itself, with main's PID namespace and credentials.
// Sessions and process groups are irrelevant: detached authored processes and
// runtime-injected RPC clients are both killed. Clients recover the saved reply
// through a later exec. A process with different credentials that we cannot kill
// makes the capture/rerun fail closed.
func quiesceHoldProcesses(ctx context.Context) error {
	return quiesceInHold(ctx, false)
}

func quiesceHoldInspection(ctx context.Context) error {
	return quiesceInHold(ctx, true)
}

func quiesceInHold(ctx context.Context, keepRuntimeExecs bool) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var proc *os.File
	defer func() {
		if proc != nil {
			_ = proc.Close()
		}
	}()
	return sweepHoldProcesses(ctx, func(ctx context.Context) (string, error) {
		if proc == nil {
			var err error
			proc, err = holdProcessTable()
			if err != nil {
				return "", err
			}
		}
		return killHoldProcesses(ctx, proc, keepRuntimeExecs)
	})
}

func holdProcessTable() (*os.File, error) {
	return openHoldProcessTable("/proc")
}

func openHoldProcessTable(path string) (*os.File, error) {
	proc, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, holdProcessFailure("hold scan unavailable; retry resume", "Open container procfs: "+err.Error())
	}
	if err = verifyHoldProcessTable(proc); err != nil {
		_ = proc.Close()
		return nil, holdProcessFailure("hold scan unavailable; retry resume", err.Error())
	}
	return proc, nil
}

func verifyHoldProcessTable(proc *os.File) error {
	var filesystem syscall.Statfs_t
	if err := syscall.Fstatfs(int(proc.Fd()), &filesystem); err != nil {
		return fmt.Errorf("stat container procfs: %w", err)
	}
	if filesystem.Type != procFilesystem {
		return errors.New("container /proc is not procfs")
	}
	// A foreign PID namespace's procfs must not supply our signal targets.
	_, parent, err := holdProcessRecord(proc, "self/stat", os.Getpid())
	if err != nil {
		return fmt.Errorf("read container process identity: %w", err)
	}
	if expected := os.Getppid(); parent != expected {
		return fmt.Errorf("container process parent mismatch: procfs=%d current=%d", parent, expected)
	}
	return nil
}

func holdProtectedProcesses(proc *os.File) (map[int]bool, error) {
	protected := map[int]bool{}
	for pid := os.Getpid(); pid > 0; {
		if protected[pid] {
			return nil, errors.New("invalid process ancestry")
		}
		protected[pid] = true
		_, parent, err := holdProcessStat(proc, pid)
		if err != nil {
			return nil, err
		}
		pid = parent
	}
	return protected, nil
}

func killHoldProcesses(ctx context.Context, proc *os.File, keepRuntimeExecs bool) (string, error) {
	protected, err := holdProtectedProcesses(proc)
	if err != nil {
		return "", err
	}
	if _, err := proc.Seek(0, 0); err != nil {
		return "", err
	}
	scan := holdProcessSweep{proc: proc, protected: protected, keepRuntimeExecs: keepRuntimeExecs}
	remaining, count := "", 0
	for {
		names, err := proc.Readdirnames(128)
		if errors.Is(err, io.EOF) {
			return strings.TrimSuffix(remaining, "; "), nil
		}
		if err != nil {
			return "", err
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			live, err := scan.kill(ctx, name)
			if err != nil {
				return "", err
			}
			if live == "" || count == 8 {
				continue
			}
			remaining += live + "; "
			count++
		}
	}
}

type holdProcessSweep struct {
	proc             *os.File
	protected        map[int]bool
	keepRuntimeExecs bool
}

func (s holdProcessSweep) kill(ctx context.Context, name string) (string, error) {
	pid, err := strconv.Atoi(name)
	if err != nil || pid <= 0 || s.protected[pid] {
		return "", nil
	}
	state, err := s.alive(ctx, pid)
	if err != nil || state == "" {
		return "", err
	}
	return signalHoldProcess(pid, state)
}

func signalHoldProcess(pid int, state string) (string, error) {
	err := syscall.Kill(pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return "", nil
	}
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return "", err
	}
	signal := "sent"
	if err != nil {
		signal = err.Error()
	}
	return fmt.Sprintf("pid=%d state=%s signal=%s", pid, state, signal), nil
}

func (s holdProcessSweep) alive(ctx context.Context, pid int) (string, error) {
	state, parent, err := holdProcessStat(s.proc, pid)
	if holdProcessGone(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// A runtime-injected client has no parent in this namespace. Keep its
	// connection alive so it can receive the inspection's final reply.
	if s.keepRuntimeExecs && parent == 0 {
		return "", nil
	}
	// An exited leader may still have live worker threads. Only skip a TGID
	// after every task is dead; reaping here would race exec.Cmd.Wait.
	if state == "Z" || state == "X" {
		live, err := holdLiveTasks(ctx, s.proc, pid)
		if err != nil || !live {
			return "", err
		}
	}
	return state, nil
}

func holdLiveTasks(ctx context.Context, proc *os.File, pid int) (bool, error) {
	path := fmt.Sprintf("%s/%d/task", proc.Name(), pid)
	fd, err := syscall.Openat(int(proc.Fd()), fmt.Sprintf("%d/task", pid), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if holdProcessGone(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open %s (euid=%d): %w", path, os.Geteuid(), err)
	}
	tasks := os.NewFile(uintptr(fd), path)
	defer tasks.Close()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		names, err := holdTaskNames(tasks.Readdirnames)
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		for _, name := range names {
			live, err := holdTaskAlive(tasks, name)
			if err != nil || live {
				return live, err
			}
		}
	}
}

func holdTaskAlive(tasks *os.File, name string) (bool, error) {
	tid, err := strconv.Atoi(name)
	if err != nil || tid <= 0 {
		return false, errors.New("invalid process task")
	}
	state, _, err := holdProcessRecord(tasks, name+"/stat", tid)
	if holdProcessGone(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return state != "Z" && state != "X", nil
}

func holdProcessGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

func holdProcessStat(proc *os.File, pid int) (string, int, error) {
	return holdProcessRecord(proc, fmt.Sprintf("%d/stat", pid), pid)
}

func holdProcessRecord(proc *os.File, path string, pid int) (string, int, error) {
	fd, err := syscall.Openat(int(proc.Fd()), path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", 0, fmt.Errorf("open %s/%s (euid=%d): %w", proc.Name(), path, os.Geteuid(), err)
	}
	f := os.NewFile(uintptr(fd), proc.Name()+"/"+path)
	defer f.Close()
	var filesystem syscall.Statfs_t
	if syscall.Fstatfs(fd, &filesystem) != nil || filesystem.Type != procFilesystem {
		return "", 0, errors.New("invalid process filesystem")
	}
	return readHoldProcessRecord(f, pid)
}

func readHoldProcessRecord(f io.Reader, pid int) (string, int, error) {
	body, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return "", 0, err
	}
	if !strings.HasPrefix(string(body), strconv.Itoa(pid)+" (") {
		return "", 0, errors.New("invalid process stat")
	}
	end := strings.LastIndexByte(string(body), ')')
	if end < 0 {
		return "", 0, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(body[end+1:]))
	if len(fields) < 2 {
		return "", 0, errors.New("invalid process stat")
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil || parent < 0 {
		return "", 0, errors.New("invalid process parent")
	}
	return fields[0], parent, nil
}
