package argojob

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/sourcecontract"
	utilexec "k8s.io/client-go/util/exec"
)

// sweptPods models the real hold Pod: the helper's process sweep kills the
// exec client that asked for the operation, so its reply never arrives and the
// server must read the stored result with a later exec.
type sweptPods struct {
	*pipelinePods
	swept *atomic.Bool
}

func (p *sweptPods) Exec(ctx context.Context, q ExecRequest) error {
	p.swept.Store(false)
	var out, diagnostic bytes.Buffer
	real := q
	q.Out, q.Err = &out, &diagnostic
	err := p.pipelinePods.Exec(ctx, q)
	if p.swept.Load() {
		return utilexec.CodeExitError{Code: 137, Err: errors.New("killed by the hold process sweep")}
	}
	_, _ = io.Copy(real.Out, &out)
	_, _ = io.Copy(real.Err, &diagnostic)
	return err
}

// The held step is the test shard downstream of the compile step, as a
// go-shard of the own build: patch one file, resume the step alone, pass.
func TestShardHoldPatchedResumeRebuildsAndPasses(t *testing.T) {
	f, q, root := execPatchRetryFixture(t)
	o := sweepHeldOwner(t, f, nil)
	o.mu.Lock()
	// The step's own script: prepared binaries match only the delivered tree;
	// a patched tree takes the fresh-build path and runs the fixed test.
	o.runtime.command = []string{"sh", "-c", `test "$(cat "$1/a")" = fixed`, "shard", root}
	o.mu.Unlock()
	if err := f.e.HoldResume(t.Context(), q); err != nil {
		t.Fatal("patched shard resume refused", publicerr.Classify(err).ID, err)
	}
	checkSubmittedFiles(t, root, map[string]string{"a": "fixed\n", "b": "C b\n"})
	r, err := f.runs.Run(t.Context(), q.Binding.RunID)
	if err != nil || r.Assistance.Patch.State != "sealed" || !slices.Equal(r.Assistance.Patch.Files, []string{"a"}) {
		t.Fatal("resume did not seal the submitted patch", r.Assistance.Patch, err)
	}
	if len(o.dispatch) != 1 {
		t.Fatal("resume did not dispatch the held step once", len(o.dispatch))
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	if result := <-o.completed; result.code != 0 {
		t.Fatal("patched shard did not pass", result.code)
	}
}

// sweepHeldOwner arms the held helper's process sweep; quiesce may refuse.
func sweepHeldOwner(t *testing.T, f *patchFixture, quiesce func(calls int) error) *holdOwner {
	t.Helper()
	pods := f.e.config.Pods.(*pipelinePods)
	swept := &atomic.Bool{}
	f.e.config.Pods = &sweptPods{pipelinePods: pods, swept: swept}
	o := f.pods.owners["test"]
	calls := 0
	o.mu.Lock()
	o.runtime.quiesce = func(context.Context) error {
		calls++
		if quiesce != nil {
			if err := quiesce(calls); err != nil {
				return err
			}
		}
		swept.Store(true)
		return nil
	}
	o.mu.Unlock()
	return o
}

type failingDeliveries struct{ InfrastructureStore }

func (failingDeliveries) Deliveries(context.Context, string) ([]runlog.InfrastructureReceipt, error) {
	return nil, errors.New("delivery evidence unavailable")
}

// Every refusal of a patched resume leaves the held tree as it found it, so
// workspace and server agree that no patch was taken.
func TestPatchedResumeRefusalLeavesHeldTreeUnchanged(t *testing.T) {
	// Untouched: decided before the patch reached the tree (no write at all).
	// Otherwise the refusal came at capture and the patch was reverted.
	for _, tc := range []struct {
		name, want string
		untouched  bool
		arrange    func(t *testing.T, f *patchFixture, q HoldResumeRequest, root string) func(int) error
	}{
		{"no delivery receipt", assistpatch.CaptureReason, true, func(t *testing.T, f *patchFixture, _ HoldResumeRequest, _ string) func(int) error {
			f.e.config.Infrastructure = emptyDeliveries(t)
			return nil
		}},
		{"other manifest digest", assistpatch.CaptureReason, true, func(t *testing.T, f *patchFixture, q HoldResumeRequest, _ string) func(int) error {
			logs := emptyDeliveries(t)
			now := f.e.config.Now()
			if err := logs.RecordInfrastructure(t.Context(), runlog.InfrastructureReceipt{RunID: q.Hold.RunID, WorkflowUID: "native", NodeID: q.Hold.NodeID, Step: q.Hold.Step, PodUID: q.Hold.PodUID, Kind: "source", StartedAt: now, FinishedAt: now, Delivered: true, AssistManifestKnown: true, AssistManifestDigest: strings.Repeat("f", 64)}); err != nil {
				t.Fatal(err)
			}
			f.e.config.Infrastructure = logs
			return nil
		}},
		{"delivery evidence unavailable", assistpatch.CaptureReason, true, func(t *testing.T, f *patchFixture, _ HoldResumeRequest, _ string) func(int) error {
			f.e.config.Infrastructure = failingDeliveries{f.e.config.Infrastructure}
			return nil
		}},
		{"manifest unreadable in Pod", assistpatch.CaptureReason, true, func(t *testing.T, f *patchFixture, _ HoldResumeRequest, _ string) func(int) error {
			o := f.pods.owners["test"]
			o.mu.Lock()
			o.manifestErr = assistpatch.CaptureUnavailable()
			o.mu.Unlock()
			return nil
		}},
		{"edited preimage", "patch does not match source", true, func(t *testing.T, _ *patchFixture, _ HoldResumeRequest, root string) func(int) error {
			writeRetrySource(t, root, "a", "local edit\n")
			return nil
		}},
		{"processes at apply", "hold processes remain", true, func(*testing.T, *patchFixture, HoldResumeRequest, string) func(int) error {
			return func(int) error {
				return holdProcessFailure("hold processes remain", "pid=9 state=S signal=operation not permitted")
			}
		}},
		{"processes at capture", "hold processes remain", false, func(*testing.T, *patchFixture, HoldResumeRequest, string) func(int) error {
			return func(calls int) error {
				if calls == 1 {
					return nil
				}
				return holdProcessFailure("hold processes remain", "pid=9 state=S signal=operation not permitted")
			}
		}},
		{"independent edit too large", assistpatch.FileBoundsReason, false, func(t *testing.T, _ *patchFixture, _ HoldResumeRequest, root string) func(int) error {
			writeRetrySource(t, root, "b", strings.Repeat("x", assistpatch.MaxFile+1))
			return nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, q, root := execPatchRetryFixture(t)
			quiesce := tc.arrange(t, f, q, root)
			checkRefusedResumeTree(t, f, refusedResume{q: q, root: root, want: tc.want, untouched: tc.untouched, quiesce: quiesce})
		})
	}
}

type refusedResume struct {
	q          HoldResumeRequest
	root, want string
	untouched  bool
	quiesce    func(int) error
}

func checkRefusedResumeTree(t *testing.T, f *patchFixture, in refusedResume) {
	t.Helper()
	q, root := in.q, in.root
	o := sweepHeldOwner(t, f, in.quiesce)
	before, written := heldTree(t, root, false), heldTree(t, root, true)
	err := f.e.HoldResume(t.Context(), q)
	if err == nil || publicerr.Classify(err).Reason() != in.want {
		t.Fatal("unexpected answer", err)
	}
	if after := heldTree(t, root, false); !maps.Equal(before, after) {
		t.Fatal("refused resume changed the held tree", changedPaths(before, after))
	}
	if after := heldTree(t, root, true); in.untouched && !maps.Equal(written, after) {
		t.Fatal("refusal was decided after a write", changedPaths(written, after))
	}
	r, readErr := f.runs.Run(t.Context(), q.Binding.RunID)
	if readErr != nil || r.Assistance.Patch.State == "sealed" || len(o.dispatch) != 0 {
		t.Fatal("refused resume recorded or dispatched a patch", r.Assistance.Patch, readErr)
	}
}

func emptyDeliveries(t *testing.T) *runlog.Store {
	t.Helper()
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })
	return logs
}

// heldTree is every path of the held source with its bytes and permissions;
// written adds each inode and modification time, which any write replaces.
func heldTree(t *testing.T, root string, written bool) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		value := info.Mode().String()
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			value += " " + sourcecontract.Digest(b)
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && written {
			value += fmt.Sprintf(" %d %d", st.Ino, info.ModTime().UnixNano())
		}
		tree[rel] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func changedPaths(before, after map[string]string) []string {
	var out []string
	for p, v := range after {
		if before[p] != v {
			out = append(out, p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			out = append(out, p)
		}
	}
	return out
}
