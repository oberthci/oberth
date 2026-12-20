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
	return quiesceInHold(ctx, nil)
}

// Snapshot before the command starts so a reused PID cannot protect a new process.
// The snapshot is used only if Git metadata needs restoring.
func prepareHoldInspection(ctx context.Context) (func(context.Context) error, error) {
	proc, err := holdProcessTable()
	if err != nil {
		return nil, err
	}
	defer proc.Close()
	prior, err := holdProcessSnapshot(ctx, proc)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error { return quiesceInHold(ctx, prior) }, nil
}

func holdProcessSnapshot(ctx context.Context, proc *os.File) (map[int]uint64, error) {
	prior := make(map[int]uint64)
	for {
		names, err := proc.Readdirnames(128)
		if errors.Is(err, io.EOF) {
			return prior, nil
		}
		if err != nil {
			return nil, err
		}
		if err := snapshotHoldProcesses(ctx, proc, names, prior); err != nil {
			return nil, err
		}
	}
}

func snapshotHoldProcesses(ctx context.Context, proc *os.File, names []string, prior map[int]uint64) error {
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}
		record, err := holdProcessStat(proc, pid)
		if holdProcessGone(err) {
			continue
		}
		if err != nil {
			return err
		}
		prior[pid] = record.start
	}
	return nil
}

func quiesceInHold(ctx context.Context, prior map[int]uint64) error {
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
		return killHoldProcesses(ctx, proc, prior)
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
	record, err := holdProcessRecord(proc, "self/stat", os.Getpid())
	if err != nil {
		return fmt.Errorf("read container process identity: %w", err)
	}
	if expected := os.Getppid(); record.parent != expected {
		return fmt.Errorf("container process parent mismatch: procfs=%d current=%d", record.parent, expected)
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
		record, err := holdProcessStat(proc, pid)
		if err != nil {
			return nil, err
		}
		pid = record.parent
	}
	return protected, nil
}

func killHoldProcesses(ctx context.Context, proc *os.File, prior map[int]uint64) (string, error) {
	protected, err := holdProtectedProcesses(proc)
	if err != nil {
		return "", err
	}
	if _, err := proc.Seek(0, 0); err != nil {
		return "", err
	}
	scan := holdProcessSweep{proc: proc, protected: protected, prior: prior}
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
	proc      *os.File
	protected map[int]bool
	prior     map[int]uint64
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
	record, err := holdProcessStat(s.proc, pid)
	if holdProcessGone(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if s.prior != nil {
		var target bool
		record, target, err = s.inspectionTarget(ctx, pid, record, func(pid int) (holdProcStat, error) {
			return holdProcessStat(s.proc, pid)
		})
		if err != nil || !target {
			return "", err
		}
	}
	// An exited leader may still have live worker threads. Only skip a TGID
	// after every task is dead; reaping here would race exec.Cmd.Wait.
	if record.state == "Z" || record.state == "X" {
		live, err := holdLiveTasks(ctx, s.proc, pid)
		if err != nil || !live {
			return "", err
		}
	}
	return record.state, nil
}

// A prior service can start children during an exec. Preserve its live lineage,
// and keep runtime-injected clients (parent zero) and their children alive.
// Orphans are reparented to the container's first process, an ancestor of the
// helper. Their origin is lost, so every new one is stopped before the undo.
func (s holdProcessSweep) inspectionTarget(ctx context.Context, pid int, record holdProcStat, read func(int) (holdProcStat, error)) (holdProcStat, bool, error) {
	target, err := s.inspectionLineage(ctx, pid, record, read)
	if !holdProcessGone(err) {
		return record, target, err
	}
	// A parent that disappeared may have reparented this process. Refresh its
	// identity and lineage in this sweep before spending the sweep-wide delay.
	record, err = read(pid)
	if holdProcessGone(err) {
		return holdProcStat{}, false, nil
	}
	if err != nil {
		return holdProcStat{}, false, err
	}
	target, err = s.inspectionLineage(ctx, pid, record, read)
	return record, target, err
}

func (s holdProcessSweep) inspectionLineage(ctx context.Context, pid int, record holdProcStat, read func(int) (holdProcStat, error)) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if start, exists := s.prior[pid]; record.parent == 0 || exists && start == record.start {
			return false, nil
		}
		if s.protected[record.parent] {
			return true, nil
		}
		pid = record.parent
		var err error
		record, err = read(pid)
		if err != nil {
			return false, err
		}
	}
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
	record, err := holdProcessRecord(tasks, name+"/stat", tid)
	if holdProcessGone(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return record.state != "Z" && record.state != "X", nil
}

func holdProcessGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

type holdProcStat struct {
	state  string
	parent int
	start  uint64
}

func holdProcessStat(proc *os.File, pid int) (holdProcStat, error) {
	return holdProcessRecord(proc, fmt.Sprintf("%d/stat", pid), pid)
}

func holdProcessRecord(proc *os.File, path string, pid int) (holdProcStat, error) {
	fd, err := syscall.Openat(int(proc.Fd()), path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return holdProcStat{}, fmt.Errorf("open %s/%s (euid=%d): %w", proc.Name(), path, os.Geteuid(), err)
	}
	f := os.NewFile(uintptr(fd), proc.Name()+"/"+path)
	defer f.Close()
	var filesystem syscall.Statfs_t
	if syscall.Fstatfs(fd, &filesystem) != nil || filesystem.Type != procFilesystem {
		return holdProcStat{}, errors.New("invalid process filesystem")
	}
	return readHoldProcessRecord(f, pid)
}

func readHoldProcessRecord(f io.Reader, pid int) (holdProcStat, error) {
	body, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return holdProcStat{}, err
	}
	if !strings.HasPrefix(string(body), strconv.Itoa(pid)+" (") {
		return holdProcStat{}, errors.New("invalid process stat")
	}
	end := strings.LastIndexByte(string(body), ')')
	if end < 0 {
		return holdProcStat{}, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(body[end+1:]))
	if len(fields) < 20 {
		return holdProcStat{}, errors.New("invalid process stat")
	}
	parent, err := strconv.Atoi(fields[1])
	if err != nil || parent < 0 {
		return holdProcStat{}, errors.New("invalid process parent")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return holdProcStat{}, errors.New("invalid process start time")
	}
	return holdProcStat{state: fields[0], parent: parent, start: start}, nil
}
