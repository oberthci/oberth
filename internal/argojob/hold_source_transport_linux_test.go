package argojob

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"k8s.io/utils/clock"
)

func TestHoldSourceTransportProcess(t *testing.T) {
	role := os.Getenv("OBERTH_HOLD_TEST_ROLE")
	if role != "source-owner" && role != "source-client" {
		return
	}
	r := namespaceRuntime(t)
	r.now = clock.RealClock{}.Now
	if role == "source-client" {
		var args []string
		if err := json.Unmarshal([]byte(os.Getenv("OBERTH_HOLD_TEST_ARGS")), &args); err != nil {
			t.Fatal(err)
		}
		os.Exit(r.client(t.Context(), args, HoldIO{Out: os.Stdout, Err: os.Stderr}))
	}
	privateMounts(t)
	if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err != nil {
		t.Fatal(err)
	}
	r.quiesce = quiesceHoldProcesses
	r.sourceRoot = filepath.Join(os.Getenv("OBERTH_HOLD_TEST_ROOT"), "source")
	if err := os.Mkdir(r.sourceRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.sourceRoot, "a"), []byte("reviewed\n"), 0644); err != nil {
		t.Fatal(err)
	}
	m, err := assistpatch.Empty().Manifest("run", "commit", "native", "uid").Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(r.root, assistpatch.ManifestFile), m, 0600); err != nil {
		t.Fatal(err)
	}
	old := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return old(key)
	}
	_, _ = startTestHoldOwner(t, r)
	_, _ = fmt.Fprintln(os.Stdout, "READY")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

type sourceNamespacePods struct {
	Pods
	t          *testing.T
	owner      *exec.Cmd
	root, self string
	calls      int
}

func (p *sourceNamespacePods) Exec(ctx context.Context, q ExecRequest) error {
	p.calls++
	args, _ := json.Marshal(q.Command[1:])
	cmd := exec.CommandContext(ctx, "nsenter", "--target", strconv.Itoa(p.owner.Process.Pid), "--user", "--preserve-credentials", "--mount", "--pid", "--", p.self, "-test.run=^TestHoldSourceTransportProcess$")
	cmd.Env = controllertest.Environment("OBERTH_HOLD_TEST_ROLE=source-client", "OBERTH_HOLD_TEST_ROOT="+p.root, "OBERTH_HOLD_TEST_ARGS="+string(args))
	cmd.Stdout, cmd.Stderr = q.Out, q.Err
	var diagnostic bytes.Buffer
	cmd.Stderr = io.MultiWriter(q.Err, &diagnostic)
	err := cmd.Run()
	p.t.Log(q.Command[1], err, diagnostic.String())
	return err
}

func TestHoldSourceSweepKillsRPCClientAndRecoversReceipt(t *testing.T) {
	t.Parallel()
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "dispatch", true: "refusal"}[changed], func(t *testing.T) {
			t.Parallel()
			pods := sourceTransportPods(t)
			f := newPatchFixture(t)
			e := f.e
			e.config.Pods = pods
			h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "patch-run", NodeID: "a", Step: "a", PodUID: "uid", Generation: 1}}
			manifest, err := os.ReadFile(filepath.Join(pods.root, "state", assistpatch.ManifestFile))
			if err != nil {
				t.Fatal(err)
			}
			f.recordManifest(t, h, sourcecontract.Digest(manifest))
			var capture assistpatch.Capture
			if err := e.patchRPC(t.Context(), h, "capture", &capture); err != nil || pods.calls < 2 {
				t.Fatal("capture client was exempted or receipt lost", pods.calls, err)
			}
			if changed {
				if err := os.WriteFile(filepath.Join(pods.root, "source", "a"), []byte("unreviewed\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			checkSourceDispatch(t, e, h, changed)
		})
	}
}

func sourceTransportPods(t *testing.T) *sourceNamespacePods {
	t.Helper()
	owner := namespaceCommand(t, "source-owner")
	owner.Args[1] = "-test.run=^TestHoldSourceTransportProcess$"
	root := strings.TrimPrefix(owner.Env[len(owner.Env)-1], "OBERTH_HOLD_TEST_ROOT=")
	input, err := owner.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	out, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	owner.Stderr = diagnostic
	if err = owner.Start(); err != nil {
		testwait.NamespaceUnavailable(t, err)
	}
	t.Cleanup(func() { _ = owner.Process.Kill(); _ = owner.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "READY\n" {
		t.Fatal(line, err, holdDiagnosticText(diagnostic))
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &sourceNamespacePods{t: t, owner: owner, root: root, self: self}
}

func checkSourceDispatch(t *testing.T, e *Executor, h model.LiveHold, changed bool) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if err := e.config.Pods.Exec(t.Context(), ExecRequest{Command: holdOperation(h, "rerun", "resume"), Out: &stdout, Err: &stderr}); err == nil {
		t.Fatal("rerun RPC client survived the sweep")
	}
	taken, frame, err := e.recoverHoldDispatch(t.Context(), HoldResumeRequest{Hold: h}, "resume")
	if changed {
		if taken || publicerr.Classify(err).ID != "hold_source_changed" {
			t.Fatal("refusal was not recovered", taken, frame, err, stderr.String())
		}
		return
	}
	if err != nil || !taken {
		t.Fatal("lost rerun receipt", frame, err, stderr.String())
	}
}
