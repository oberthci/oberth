package argojob

import (
	"context"
	"errors"
	"fmt"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/sys/unix"
)

// Run protection and seccomp only in disposable subprocesses, never the gate.
func TestHoldProtectedProcfsAccess(t *testing.T) {
	cmd := procfsAccessProcess(t, "scan")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal("protected procfs access failed", err, string(out))
	} else {
		t.Log(string(out))
	}
}

func procfsAccessProcess(t *testing.T, role string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHoldProcfsAccessProcess$", "-test.v")
	cmd.Env = controllertest.Environment("OBERTH_HOLD_PROCFS_ROLE="+role, "GORACE=atexit_sleep_ms=0")
	return cmd
}

func TestHoldProcfsAccessProcess(t *testing.T) {
	role := os.Getenv("OBERTH_HOLD_PROCFS_ROLE")
	if role == "" {
		return
	}
	// Linux credentials and seccomp are per-thread; keep every access on the
	// thread whose capabilities are dropped below.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Pin normal reads without any effective or permitted capabilities, including
	// SYS_PTRACE, even when the landing gate itself runs as root.
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	capabilities := [2]unix.CapUserData{}
	if err := unix.Capset(&header, &capabilities[0]); err != nil {
		t.Fatal(err)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := protectHoldClient(); err != nil {
		t.Fatal(err)
	}
	if role == "peer" {
		_, _ = fmt.Fprintln(os.Stdout, "ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	listener, err := bindHoldSocket(t.Context(), fmt.Sprintf("@oberth-procfs-test-%d", os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	logHoldProcfsFacts(t)
	proc, err := holdProcessTable() // Real procfs, including filesystem/PID checks.
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	if _, err := holdProtectedProcesses(proc); err != nil {
		t.Fatal("protected wrapper cannot read ancestry", err)
	}
	checkProtectedProcfsPeer(t, proc)
	checkDeniedProcfsRecord(t, proc)
}

func checkProtectedProcfsPeer(t *testing.T, proc *os.File) {
	t.Helper()
	cmd := procfsAccessProcess(t, "peer")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	out := startHoldClientProcess(t, cmd)
	// -test.v writes its RUN line before entering the protected child.
	for {
		line, err := out.ReadString('\n')
		if err != nil {
			t.Fatal("protected peer did not become ready", line, err)
		}
		if line == "ready\n" {
			break
		}
	}
	pid := cmd.Process.Pid
	state, parent, err := holdProcessStat(proc, pid)
	if err != nil || state == "" || parent != os.Getpid() {
		t.Fatal("non-dumpable peer stat denied or misidentified", state, parent, err)
	}
	live, err := holdLiveTasks(t.Context(), proc, pid)
	if err != nil || !live {
		t.Fatal("non-dumpable peer tasks denied or missing", live, err)
	}
}

func checkDeniedProcfsRecord(t *testing.T, proc *os.File) {
	t.Helper()
	// A controlled syscall policy denies openat on the already validated real
	// procfs fd. This pins EACCES propagation, not the deployment's policy.
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // syscall number
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_OPENAT, Jf: 3},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16}, // args[0]: dirfd
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: uint32(proc.Fd()), Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EACCES)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)), 0, 0); err != nil {
		t.Fatal(err)
	}
	runtime.KeepAlive(program)
	runtime.KeepAlive(filter)
	_, _, err := holdProcessStat(proc, os.Getpid())
	path := fmt.Sprintf("open /proc/%d/stat (euid=%d):", os.Getpid(), os.Geteuid())
	if !errors.Is(err, unix.EACCES) || !strings.Contains(fmt.Sprint(err), path) {
		t.Fatal("real procfs denial lost path, helper identity or errno", err)
	}
	_, taskErr := holdLiveTasks(t.Context(), proc, os.Getpid())
	taskPath := fmt.Sprintf("open /proc/%d/task (euid=%d):", os.Getpid(), os.Geteuid())
	if !errors.Is(taskErr, unix.EACCES) || !strings.Contains(fmt.Sprint(taskErr), taskPath) {
		t.Fatal("real task directory denial lost path, helper identity or errno", taskErr)
	}
	failure := publicerr.Classify(sweepHoldProcesses(t.Context(), func(_ context.Context) (string, error) { return "", err }))
	if failure.Reason() != "hold scan unavailable; retry resume" || !strings.Contains(failure.Detail, path) {
		t.Fatal("real procfs denial lost public cause", failure)
	}
}

func logHoldProcfsFacts(t *testing.T) {
	t.Helper()
	dumpable, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil || dumpable != 0 {
		t.Fatal("fixture did not retain helper protection", dumpable, err)
	}
	for _, path := range []string{"/proc/thread-self/status", "/proc/self/mountinfo"} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.SplitSeq(string(body), "\n") {
			key, _, _ := strings.Cut(line, ":")
			if slices.Contains([]string{"Uid", "Gid", "CapInh", "CapPrm", "CapEff", "CapBnd", "CapAmb", "Seccomp", "NoNewPrivs"}, key) || strings.Contains(line, " - proc ") {
				t.Log(line)
			}
		}
	}
	pidns, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("PID namespace:", pidns, "dumpable:", dumpable)
}
