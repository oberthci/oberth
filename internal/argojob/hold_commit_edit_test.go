package argojob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type commitArchiveBody struct{ *bytes.Reader }

func (commitArchiveBody) Close() error { return nil }

// A commit that still fails leaves its checkout in the Pod. A live edit on top
// must reach the patch that a person reads and the one that the resume seals.
func TestLiveCommitThenLiveEditRecordsBoth(t *testing.T) {
	f := newPatchFixture(t)
	fix := strings.Repeat("b", 40)
	archive := patchArchive(t, map[string]string{"a": "F a\n", "b": "C b\n", ".git/HEAD": fix + "\n", ".git/index": string(readIndexFile(t, indexRepository(t, "sha1")))})
	source := f.e.config.AssistSource
	f.e.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		if b.Revision.Commit == fix {
			return commitArchiveBody{bytes.NewReader(archive)}, map[string]int64{"a": 0100644, "b": 0100644}, nil
		}
		return source(ctx, b)
	}
	f.e.config.AssistChanges = func(context.Context, sourcecontract.Revision, string, int) (map[string]bool, error) {
		return map[string]bool{"a": true}, nil
	}
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	h, root := f.hold(t, "a", f.base, nil)
	f.failLiveCommit(t, h, fix)
	h.Generation = 2
	f.recordCycle(t, h, stateport.AssistCycleChange{Operation: "pickup"})
	if err := os.Remove(filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	writeIndexFile(t, filepath.Join(root, "b"), []byte("live b\n"))
	r, err := f.runs.Run(t.Context(), h.RunID)
	requirePatchStep(t, err)
	head, err := f.runs.AssistPatchHead(t.Context(), h.RunID)
	requirePatchStep(t, err)
	if head.FixSHA != fix {
		t.Fatal("the commit does not head the patch chain", head)
	}
	f.requirePatchReadsPod(t, r)
	requirePatchStep(t, f.fold(t, h))
	requirePatchStep(t, f.e.patches.With(t.Context(), h.RunID, func(s *assistpatch.State, _ bool) error {
		if !bytes.Contains(s.Patch, []byte("+F a")) || !bytes.Contains(s.Patch, []byte("+live b")) {
			t.Fatal("the sealed patch lost a part", string(s.Patch))
		}
		return nil
	}))
}

type offlineWorkflows struct{ Workflows }

func (offlineWorkflows) Get(context.Context, string, meta.GetOptions) (*wf.Workflow, error) {
	return nil, errors.New("the read asks the cluster for the hold")
}

// The recorded commit patch alone would hide the edit from its reader.
func (f *patchFixture) requirePatchReadsPod(t *testing.T, r stateport.Run) {
	t.Helper()
	before := f.e.config.Workflows
	f.e.config.Workflows = offlineWorkflows{}
	defer func() { f.e.config.Workflows = before }()
	requirePatchStep(t, f.e.patches.With(t.Context(), r.ID, func(s *assistpatch.State, present bool) error {
		if _, err := f.e.patchCandidate(t.Context(), patchRead{binding: f.binding, run: r}, s, present); err == nil {
			t.Fatal("a patch read omitted the live edit")
		}
		return nil
	}))
}

func requirePatchStep(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (f *patchFixture) recordCycle(t *testing.T, h model.LiveHold, c stateport.AssistCycleChange) {
	t.Helper()
	r, err := f.runs.Run(t.Context(), h.RunID)
	requirePatchStep(t, err)
	c.NativeUID, c.Generation = "native", h.Generation
	requirePatchStep(t, f.runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, stateport.HoldAction{RunID: h.RunID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &c}))
}

func (f *patchFixture) sendLiveCommit(t *testing.T, h model.LiveHold, fix sourcecontract.Binding, next assistpatch.State) {
	t.Helper()
	manifest, err := next.Manifest(h.RunID, f.b.Revision.Commit, "native", h.PodUID).Encode()
	requirePatchStep(t, err)
	body, _, err := f.e.config.AssistSource(t.Context(), fix)
	requirePatchStep(t, err)
	payload, err := commitArchivePayload(t.Context(), body, manifest)
	requirePatchStep(t, err)
	for _, op := range []string{"stage-commit", "rerun"} {
		command := append(holdOperation(h, op, "cycle-1"), "--fix-sha", fix.Revision.Commit)
		requirePatchStep(t, f.pods.Exec(t.Context(), ExecRequest{Pod: h.PodName, Command: command, In: payload, Out: io.Discard, Err: io.Discard}))
	}
}

func (f *patchFixture) failLiveCommit(t *testing.T, h model.LiveHold, fix string) {
	t.Helper()
	binding := f.b
	binding.Revision.Commit = fix
	q := HoldResumeRequest{Binding: f.binding, Hold: h, CommitSource: []sourcecontract.Binding{binding}}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	cycle, err := f.runs.AssistCycle(t.Context(), patchCycleQuery(q))
	requirePatchStep(t, err)
	r, err := f.runs.Run(t.Context(), h.RunID)
	requirePatchStep(t, err)
	in, err := f.e.commitPatchInputs(t.Context(), q, w, r)
	requirePatchStep(t, err)
	before := in.before
	next, err := f.e.buildCommitPatch(t.Context(), r, cycle.Sequence, in)
	requirePatchStep(t, err)
	requirePatchStep(t, f.e.checkpointPatch(t.Context(), q, before, next))
	f.sendLiveCommit(t, h, binding, next)
	patch := next.Metadata
	patch.Version = 0
	f.recordCycle(t, h, stateport.AssistCycleChange{Operation: "resume", FixSHA: fix, Patch: &patch, BeforeDigest: before.Chain, AfterDigest: next.Chain})
	o := f.pods.owners[h.PodName]
	if o.finishAuthored(t.Context(), holdCommandResult{request: <-o.dispatch, code: 7}) || o.generation != 2 {
		t.Fatal("the failed commit did not hold again")
	}
}
