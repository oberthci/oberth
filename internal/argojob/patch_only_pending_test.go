package argojob

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPatchOnlyPendingSubmissionSurvivesRetry(t *testing.T) {
	for _, failure := range []string{"workflow refresh", "checkpoint"} {
		for _, retry := range []string{"exact", "different", "omitted"} {
			t.Run(failure+"/"+retry, func(t *testing.T) { checkPendingSubmissionRetry(t, failure, retry) })
		}
	}
}

func checkPendingSubmissionRetry(t *testing.T, failure, retry string) {
	t.Helper()
	f, q, w := pendingSubmissionFixture(t)
	o := f.pods.owners[q.Hold.PodName]
	if failure == "workflow refresh" {
		f.e.config.Workflows = unavailableSubmissionWorkflow{}
	} else {
		f.e.config.Runs = &rejectedPatchCheckpoint{checkpointRuns: f.runs}
	}
	if err := f.e.foldHeldPatch(t.Context(), q, w); err == nil {
		t.Fatal("checkpoint failure missing")
	}
	assertSourceCaptured(t, o, false)
	got, err := os.ReadFile(filepath.Join(o.sourceRoot(), "a"))
	if err != nil || string(got) != "fixed\n" {
		t.Fatal("fixture did not apply before checkpoint", err)
	}
	f.retryPendingSubmission(t, q, w, retry)
	if refusal := o.checkRerun(t.Context()); refusal != nil {
		t.Fatal(refusal)
	}
	checkPendingSubmissionExport(t, f, q.Hold.RunID)
}

type unavailableSubmissionWorkflow struct{ Workflows }

func (unavailableSubmissionWorkflow) Get(context.Context, string, meta.GetOptions) (*wf.Workflow, error) {
	return nil, errors.New("workflow refresh unavailable")
}

func TestPatchOnlyPendingSubmissionIdentity(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	s, err := assistpatch.ParseSubmission(t.Context(), recoveryPatch)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Capture(t.Context(), map[string]assistpatch.File{"a": {Data: []byte("C a\n")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.applySubmission(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	o.unseal()
	for _, field := range []string{"preimage", "postimage", "delivered"} {
		t.Run(field, func(t *testing.T) {
			other := assistpatch.Capture{Changes: maps.Clone(c.Changes), Delivered: maps.Clone(c.Delivered)}
			change := other.Changes["a"]
			switch field {
			case "preimage":
				change.Before = assistpatch.File{Data: []byte("different\n")}.Stamp()
			case "postimage":
				change.File = assistpatch.File{Data: []byte("different\n")}
			case "delivered":
				other.Delivered["a"] = assistpatch.Stamp{}
			}
			other.Changes["a"] = change
			if err := o.applySubmission(t.Context(), &other); err == nil {
				t.Fatal("changed pending identity accepted", field)
			}
		})
	}
	if err := o.applySubmission(t.Context(), &c); err != nil {
		t.Fatal("refusals changed pending identity", err)
	}
	if _, err := o.patchValue(t.Context(), "capture"); err != nil {
		t.Fatal(err)
	}
	o.acceptCapture()
	o.generation++
	next := assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: c.Changes["a"].File.Stamp(), File: assistpatch.File{Data: []byte("next generation\n")}}}}
	if err := o.applySubmission(t.Context(), &next); err != nil {
		t.Fatal("accepted submission blocked next generation", err)
	}
}

func pendingSubmissionFixture(t *testing.T) (*patchFixture, HoldResumeRequest, *wf.Workflow) {
	t.Helper()
	f := newPatchFixture(t)
	f.binding.RepositoryID, f.binding.Ref, f.binding.Trigger = 1, "refs/heads/work", "branch"
	f.binding.Identity = sourcecontract.Digest([]byte("pipeline admission"))
	f.binding.SpecSHA256 = sourcecontract.Digest([]byte("pipeline spec"))
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	h, _ := f.hold(t, "a", f.base, nil)
	o := f.pods.owners[h.PodName]
	o.config.patchOnly = true
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries[0].HoldPatchOnly = "shared storage"
	f.runs.SeedRun(r)
	q := HoldResumeRequest{Binding: f.binding, Hold: h, Patch: recoveryPatch}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	return f, q, w
}

func (f *patchFixture) retryPendingSubmission(t *testing.T, q HoldResumeRequest, w *wf.Workflow, retry string) {
	t.Helper()
	f.e.config.Runs = f.runs
	f.e.config.Workflows = nil
	if retry == "different" {
		q.Patch = strings.NewReplacer("a/a", "a/b", "b/a", "b/b", "C a", "C b", "fixed", "other").Replace(recoveryPatch)
	}
	if retry == "omitted" {
		q.Patch = ""
	}
	err := f.e.foldHeldPatch(t.Context(), q, w)
	if retry == "different" {
		if err == nil || publicerr.Classify(err).Reason() != "pending source changed" {
			t.Fatal("different retry forgot pending source", err)
		}
		got, err := os.ReadFile(filepath.Join(f.pods.owners[q.Hold.PodName].sourceRoot(), "b"))
		if err != nil || string(got) != "C b\n" {
			t.Fatal("refused retry wrote source", err)
		}
		q.Patch = recoveryPatch
		if err = f.e.foldHeldPatch(t.Context(), q, w); err != nil {
			t.Fatal("exact recovery after refusal failed", err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func checkPendingSubmissionExport(t *testing.T, f *patchFixture, id string) {
	t.Helper()
	current, err := f.runs.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	finished := f.e.config.Now()
	current.Status, current.FinishedAt = stepmodel.RunPassed, &finished
	f.runs.SeedRun(current)
	f.e.patches = assistpatch.NewMemory()
	exported, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err != nil || !strings.Contains(exported.Patch, "+fixed\n") || strings.Contains(exported.Patch, "+other\n") {
		t.Fatal("pending fix missing from exported patch", exported.Patch, err)
	}
	archive, _ := f.deliver(t, "fresh")
	fresh := unpackPatchArchive(t, archive)
	checkSubmittedFiles(t, fresh, map[string]string{"a": "fixed\n", "b": "C b\n"})
}
