package argojob

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func runHoldImpostor(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("unix", (holdRuntime{}).socketName(os.Getenv("OBERTH_HOLD_IMPOSTOR_UID")))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	fmt.Println("ready")
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		var request holdRequest
		if readHoldFrame(conn, &request) == nil {
			// An impostor may know and echo the old identity. The client must
			// overwrite that claim using the kernel's credentials.
			claimed, _ := parseHoldProcess(os.Getenv("OBERTH_HOLD_IMPOSTOR_OWNER"))
			_ = writeHoldFrame(conn, holdFrame{Owner: claimed, Type: "held", Generation: 99, HeldSince: time.Unix(100, 0), TTL: 1200, RemainingMS: 60000})
		}
		_ = conn.Close()
	}
}

func startHoldTestProcess(t *testing.T, cmd *exec.Cmd) *bufio.Reader {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return bufio.NewReader(out)
}

func TestHoldOwnerDeathRebindRefused(t *testing.T) {
	cmd, uid, _ := holdSocketProcess(t, "owner", "exit 7")
	ready := &holdReadyWriter{ready: make(chan struct{})}
	cmd.Stderr = ready
	stdout := startHoldTestProcess(t, cmd)
	line, err := stdout.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	owner, err := parseHoldProcess(line)
	if err != nil || owner.PID != int32(cmd.Process.Pid) {
		t.Fatal("first log line did not identify the real owner", line, err)
	}
	select {
	case <-ready.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("owner did not enter hold")
	}
	pods := &identityProbePods{line: ownerLogLine(line), uid: uid}
	e := newExecutor(Config{Pods: pods})
	t.Cleanup(e.queue.ShutDown)
	h := model.LiveHold{HeldNotice: model.HeldNotice{PodUID: uid}, PodName: "held"}
	if err := e.queryHoldStatus(t.Context(), &h); err != nil || h.Generation != 1 || h.State != "held" {
		t.Fatal("real owner rejected", h, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	impostor, _, _ := holdSocketProcess(t, "impostor", "")
	impostor.Env = append(impostor.Env, "OBERTH_HOLD_IMPOSTOR_UID="+uid, "OBERTH_HOLD_IMPOSTOR_OWNER="+owner.line())
	if line, err := startHoldTestProcess(t, impostor).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatal("impostor did not rebind the abstract name", line, err)
	}
	pods.checkReboundHold(t, e, h, owner)
}

func (pods *identityProbePods) checkReboundHold(t *testing.T, e *Executor, h model.LiveHold, owner holdProcess) {
	t.Helper()
	// This is the reviewer's gen=99 probe. It still reaches the new process
	// without an expected identity, but the client cannot misreport its peer.
	var diagnostic bytes.Buffer
	code := (holdRuntime{}).client(t.Context(), []string{"status", "--pod-uid", h.PodUID}, HoldIO{Out: io.Discard, Err: &diagnostic})
	frame, _, ok := holdReply(diagnostic.Bytes())
	if code != 0 || !ok || frame.Generation != 99 || !frame.Owner.valid() || frame.Owner == owner {
		t.Fatal("probe did not report the replacement process", code, diagnostic.String())
	}
	if err := e.queryHoldStatus(t.Context(), &h); !isOwnerChanged(err) || h.State != "held" || h.Generation != 1 || h.Actionable || h.Reason != "hold owner changed" {
		t.Fatal("server accepted rebound owner", h, err)
	}
	pods.checkTerminalOwnerFence(t, e, h, frame.Owner)
	checkPinnedClientRefuses(t, h, owner)
}

func (pods *identityProbePods) checkTerminalOwnerFence(t *testing.T, e *Executor, h model.LiveHold, replacement holdProcess) {
	t.Helper()
	execs := pods.execs
	// Even changing the log head and requesting a later generation cannot
	// revive the same Pod after its owner dies.
	pods.line, h.Generation = replacement.line(), 99
	for _, op := range []string{"status", "capture", "exec", "rerun"} {
		err := e.execHold(t.Context(), h, ExecRequest{Pod: h.PodName, Container: "main", Command: holdOperation(h, op, "after-death"), Out: io.Discard, Err: io.Discard})
		if !isOwnerChanged(err) || pods.execs != execs {
			t.Fatal("dead owner was re-enrolled", op, err, pods.execs)
		}
	}
}

func checkPinnedClientRefuses(t *testing.T, h model.LiveHold, owner holdProcess) {
	t.Helper()
	var diagnostic bytes.Buffer
	args := []string{"status", "--pod-uid", h.PodUID, "--owner-pid", strconv.Itoa(int(owner.PID)), "--owner-start", strconv.FormatUint(owner.Start, 10)}
	if code := (holdRuntime{}).client(t.Context(), args, HoldIO{Out: io.Discard, Err: &diagnostic}); code != 122 || !strings.Contains(diagnostic.String(), "hold owner changed") {
		t.Fatal("client sent a request to the impostor", code, diagnostic.String())
	}
}
