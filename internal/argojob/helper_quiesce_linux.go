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
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	proc, err := holdProcessTable()
	if err != nil {
		return err
	}
	defer proc.Close()
	return sweepHoldProcesses(ctx, func(ctx context.Context) (string, error) {
		return killHoldProcesses(ctx, proc)
	})
}

func sweepHoldProcesses(ctx context.Context, scan func(context.Context) (string, error)) error {
	remaining := ""
	for ctx.Err() == nil {
		observation, err := scan(ctx)
		remaining = observation
		if err != nil {
			return holdProcessFailure("hold process scan unavailable", err.Error())
		}
		// Even an empty result cannot grant dispatch after its scan budget ended.
		if ctx.Err() != nil {
			break
		}
		if remaining == "" {
			return nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return holdProcessFailure("hold process scan unavailable", "Cleanup ended before a complete empty sweep. Last observation: "+remaining)
}

func holdProcessTable() (*os.File, error) {
	proc, err := os.OpenFile("/proc", os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, holdProcessFailure("hold process scan unavailable", "Container procfs or process ancestry could not be verified.")
	}
	var filesystem syscall.Statfs_t
	valid := syscall.Fstatfs(int(proc.Fd()), &filesystem) == nil && filesystem.Type == procFilesystem
	// A foreign PID namespace's procfs must not supply our signal targets.
	_, parent, err := holdProcessRecord(proc, "self/stat", os.Getpid())
	if !valid || err != nil || parent != os.Getppid() {
		_ = proc.Close()
		return nil, holdProcessFailure("hold process scan unavailable", "Container procfs or process ancestry could not be verified.")
	}
	return proc, nil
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

func killHoldProcesses(ctx context.Context, proc *os.File) (string, error) {
	protected, err := holdProtectedProcesses(proc)
	if err != nil {
		return "", err
	}
	if _, err := proc.Seek(0, 0); err != nil {
		return "", err
	}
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
			live, err := killHoldProcess(ctx, proc, name, protected)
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

func killHoldProcess(ctx context.Context, proc *os.File, name string, protected map[int]bool) (string, error) {
	pid, err := strconv.Atoi(name)
	if err != nil || pid <= 0 || protected[pid] {
		return "", nil
	}
	state, err := holdProcessAlive(ctx, proc, pid)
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

func holdProcessAlive(ctx context.Context, proc *os.File, pid int) (string, error) {
	state, _, err := holdProcessStat(proc, pid)
	if holdProcessGone(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// An exited leader may still have live worker threads. Only skip a TGID
	// after every task is dead; reaping here would race exec.Cmd.Wait.
	if state == "Z" || state == "X" {
		live, err := holdLiveTasks(ctx, proc, pid)
		if err != nil || !live {
			return "", err
		}
	}
	return state, nil
}

func holdLiveTasks(ctx context.Context, proc *os.File, pid int) (bool, error) {
	fd, err := syscall.Openat(int(proc.Fd()), fmt.Sprintf("%d/task", pid), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if holdProcessGone(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	tasks := os.NewFile(uintptr(fd), "process tasks")
	defer tasks.Close()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		names, err := tasks.Readdirnames(128)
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
		return "", 0, err
	}
	f := os.NewFile(uintptr(fd), "process stat")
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
