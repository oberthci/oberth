package argojob

import (
	"bufio"
	"bytes"
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These processes use private user, mount and PID namespaces, never a cluster.
func TestHoldNamespaceProcess(t *testing.T) {
	switch os.Getenv("OBERTH_HOLD_TEST_ROLE") {
	case "owner":
		namespaceOwner(t)
	case "peer":
		r := namespaceRuntime(t)
		if code := r.client(t.Context(), []string{"rerun", "--pod-uid", "uid", "--generation", "1", "--operation-id", "cycle-1"}, HoldIO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}); code != 0 {
			os.Exit(code)
		}
	}
}

func namespaceRuntime(t *testing.T) holdRuntime {
	t.Helper()
	r, _ := testHoldRuntime(t)
	r.root = filepath.Join(os.Getenv("OBERTH_HOLD_TEST_ROOT"), "state")
	r.socket = filepath.Join(r.root, "hold.sock")
	r.rerunPeer = serverRerunPeer
	return r
}

func privateMounts(t *testing.T) {
	t.Helper()
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
}

func namespaceOwner(t *testing.T) {
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("OBERTH_HOLD_TEST_FAKE_PROC") == "1" {
		spoofProc(t)
	}
	r := namespaceRuntime(t)
	o, _ := startTestHoldOwner(t, r)
	_, _ = fmt.Fprintln(os.Stdout, "READY")
	select {
	case <-o.done:
		// PID 1 must outlive the injected peer, including its clean exit
		// after reading the admission reply. Parent cleanup closes stdin.
		_, _ = io.Copy(io.Discard, os.Stdin)
	case <-time.After(20 * time.Second):
		t.Fatal("namespace hold did not end")
	}
}

func spoofProc(t *testing.T) {
	t.Helper()
	real := filepath.Join(os.Getenv("OBERTH_HOLD_TEST_ROOT"), "real-proc")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("/proc", real, "", syscall.MS_BIND, ""); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mount("tmpfs", "/proc", "tmpfs", 0, "size=1m"); err != nil {
		t.Fatal(err)
	}
	// Test instrumentation can still inspect itself; numeric peer records are forged.
	for _, name := range []string{"self", "thread-self"} {
		if err := os.Symlink(filepath.Join(real, name), filepath.Join("/proc", name)); err != nil {
			t.Fatal(err)
		}
	}
	for pid := 1; pid < 64; pid++ {
		dir := fmt.Sprintf("/proc/%d", pid)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), fmt.Appendf(nil, "%d (peer) S 0\n", pid), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFakeProcCannotGrantRerun(t *testing.T) {
	t.Setenv("OBERTH_HOLD_TEST_FAKE_PROC", "1")
	TestInspectionCannotInvokeRerunEvenWithoutSecrets(t)
}

func namespaceCommand(t *testing.T, role string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := holdTempDir(t)
	for _, dir := range []string{"state"} {
		if err = os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// In-process hold clients make this test binary non-dumpable; a non-dumpable
	// parent cannot write a new user namespace's ID maps, so restore it first.
	if err = unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestHoldNamespaceProcess$", "-test.timeout=30s")
	cmd.Env = controllertest.Environment("OBERTH_HOLD_TEST_FAKE_PROC="+os.Getenv("OBERTH_HOLD_TEST_FAKE_PROC"), "OBERTH_HOLD_TEST_WRITER="+os.Getenv("OBERTH_HOLD_TEST_WRITER"), "OBERTH_HOLD_TEST_ROLE="+role, "OBERTH_HOLD_TEST_ROOT="+root)
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}, GidMappingsEnableSetgroups: false}
	return cmd
}

func startNamespaceOwner(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	cmd := namespaceCommand(t, "owner")
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		testwait.NamespaceUnavailable(t, err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	reader := bufio.NewReader(out)
	line, err := reader.ReadString('\n')
	if err != nil || line != "READY\n" {
		_ = cmd.Process.Kill()
		remaining, _ := io.ReadAll(reader)
		_ = cmd.Wait() // Join the diagnostic writer before inspecting its buffer.
		t.Fatal("namespace owner unavailable", line, err, string(remaining), diagnostic.String())
	}
	root := strings.TrimPrefix(cmd.Env[len(cmd.Env)-1], "OBERTH_HOLD_TEST_ROOT=")
	return cmd, root
}

func TestInspectionCannotInvokeRerunEvenWithoutSecrets(t *testing.T) {
	_, root := startNamespaceOwner(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The inspection is a real child of the owner, even without secret routes.
	command := []string{"env", "OBERTH_HOLD_TEST_ROLE=peer", self, "-test.run=^TestHoldNamespaceProcess$"}
	socket := filepath.Join(root, "state", "hold.sock")
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, Generation: 1, OperationID: "test", Op: "exec", UID: "uid", Argv: command})
	var output string
	for {
		frame := next()
		output += string(frame.Data)
		if frame.Type != "out" && frame.Type != "err" && frame.Type != "exit" {
			t.Fatal("inspection reran its own authored command", frame, output)
		}
		if frame.Type == "exit" {
			if frame.Code != 120 || !strings.Contains(output, "rerun requires server exec") {
				t.Fatal("inspection reran its own authored command", frame, output)
			}
			break
		}
	}
	_, next = sendHold(t, socket, holdRequest{Version: holdProtocol, Generation: 1, OperationID: "test", Op: "status", UID: "uid"})
	if frame := next(); frame.Type != "held" {
		t.Fatal("refused inspection released hold", frame)
	}
}

func TestServerExecParentZeroCanRerun(t *testing.T) {
	owner, root := startNamespaceOwner(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The namespace's init is not this process's parent: the kernel reports 0.
	cmd := exec.CommandContext(t.Context(), "nsenter", "--target", strconv.Itoa(owner.Process.Pid), "--user", "--preserve-credentials", "--mount", "--pid", "--", self, "-test.run=^TestHoldNamespaceProcess$")
	cmd.Env = controllertest.Environment("OBERTH_HOLD_TEST_ROLE=peer", "OBERTH_HOLD_TEST_ROOT="+root)
	if out, err := cmd.CombinedOutput(); err != nil || !bytes.Contains(out, []byte(`"t":"rerunning"`)) {
		t.Fatal("server exec with parent zero refused", string(out), err)
	}
}
