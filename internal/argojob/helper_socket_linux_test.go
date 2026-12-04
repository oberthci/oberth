package argojob

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"k8s.io/utils/clock"
)

func TestHoldSocketLinuxProcess(t *testing.T) {
	role := os.Getenv("OBERTH_HOLD_SOCKET_ROLE")
	if role == "" {
		return
	}
	r, _ := testHoldRuntime(t)
	r.root, r.socket, r.listen = os.Getenv("OBERTH_HOLD_SOCKET_ROOT"), "", bindHoldSocket
	r.env, r.now, r.after = os.Getenv, clock.RealClock{}.Now, time.After
	r.peerProcess = nil
	if role == "impostor" {
		runHoldImpostor(t)
		return
	}
	if role == "dumpable" {
		if err := unix.Prctl(unix.PR_SET_DUMPABLE, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		r.listen = func(ctx context.Context, name string) (net.Listener, error) {
			listener, err := bindHoldSocket(ctx, name)
			if err != nil {
				return nil, err
			}
			dumpable, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
			if err != nil || dumpable != 0 {
				_ = listener.Close()
				t.Fatal("hold owner is dumpable before authored command", dumpable, err)
			}
			return listener, nil
		}
	}
	code := r.run(t.Context(), []string{"sh", "-c", os.Getenv("OBERTH_HOLD_SOCKET_COMMAND")}, HoldIO{In: os.Stdin, Out: os.Stdout, Err: os.Stderr})
	if code != 0 {
		os.Exit(code)
	}
}

func holdSocketProcess(t *testing.T, role, command string) (*exec.Cmd, string, string) {
	t.Helper()
	root := holdTempDir(t)
	uid := fmt.Sprintf("%d-%s", os.Getpid(), filepath.Base(root))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHoldSocketLinuxProcess$", "-test.timeout=8s")
	cmd.Env = append(os.Environ(), "OBERTH_HOLD_SOCKET_ROLE="+role, "OBERTH_HOLD_SOCKET_ROOT="+root, "OBERTH_HOLD_SOCKET_COMMAND="+command,
		"OBERTH_HOLD_ATTEMPT=0", "OBERTH_HOLD_LIMIT=0", "OBERTH_HOLD_TTL=60", "OBERTH_HOLD_PROTOCOL=3", "OBERTH_HOLD_POD_UID="+uid, "GORACE=atexit_sleep_ms=0")
	return cmd, uid, root
}

func TestHoldAbstractSocketNameTaken(t *testing.T) {
	cmd, uid, root := holdSocketProcess(t, "occupied", `touch "$OBERTH_HOLD_SOCKET_ROOT/command"`)
	listener, err := net.Listen("unix", (holdRuntime{}).socketName(uid))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	out, err := cmd.CombinedOutput()
	if commandStatus(err) != 125 || !bytes.Contains(out, []byte("hold socket name taken; abandon the hold")) {
		t.Fatal("pre-bound abstract name did not refuse arming", err, string(out))
	}
	if _, err := os.Stat(filepath.Join(root, "command")); !os.IsNotExist(err) {
		t.Fatal("authored command ran before binding", err)
	}
}

func TestHoldOwnerNotDumpable(t *testing.T) {
	cmd, _, root := holdSocketProcess(t, "dumpable", `touch "$OBERTH_HOLD_SOCKET_ROOT/command"`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal("owner dumpability check failed", err, string(out))
	}
	if _, err := os.Stat(filepath.Join(root, "command")); err != nil {
		t.Fatal("protected owner did not start authored command", err)
	}
}

func TestHoldOwnerIdentityPrecedesAuthoredOutput(t *testing.T) {
	cmd, _, _ := holdSocketProcess(t, "owner", "printf 'authored output\\n'")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	first, rest, ok := strings.Cut(string(out), "\n")
	owner, err := parseHoldProcess(first + "\n")
	if !ok || err != nil || owner.PID != int32(cmd.Process.Pid) || !strings.HasPrefix(rest, "authored output\n") {
		t.Fatal("authored output preceded the owner identity", string(out), err)
	}
}

func TestHoldAbstractSocketRealOwner(t *testing.T) {
	cmd, uid, root := holdSocketProcess(t, "owner", "exit 7")
	listenForgedHold(t, filepath.Join(root, "hold.sock"))
	ready := &holdReadyWriter{ready: make(chan struct{})}
	cmd.Stderr = ready
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	select {
	case <-ready.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("real owner did not arm")
	}
	// An exec client's environment cannot redirect the server-provided UID.
	r := holdRuntime{env: func(string) string { return "another-pod" }}
	var out, diagnostic bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	code := r.client(ctx, []string{"status", "--pod-uid", uid}, HoldIO{Out: &out, Err: &diagnostic})
	frame, _, ok := holdReply(diagnostic.Bytes())
	if code != 0 || !ok || frame.Type != "held" || frame.Generation != 1 || out.Len() != 0 {
		t.Fatal("client did not accept the real abstract owner", code, out.String(), diagnostic.String())
	}
	diagnostic.Reset()
	if code := r.client(ctx, []string{"status", "--pod-uid", uid + "-other"}, HoldIO{Out: io.Discard, Err: &diagnostic}); code != 122 || !strings.Contains(diagnostic.String(), "Abandon the hold.") {
		t.Fatal("client crossed pod socket names", code, diagnostic.String())
	}
}
