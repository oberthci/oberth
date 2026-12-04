package argojob

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHeldPatchInvalidatesEarlierSourcePass(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty patch", true: "source patch"}[changed], func(t *testing.T) {
			checkHeldPatchInvalidation(t, changed)
		})
	}
}

func checkHeldPatchInvalidation(t *testing.T, changed bool) {
	t.Helper()
	f := newPatchFixture(t)
	h, root := f.hold(t, "b", f.base, nil)
	w := passedPatchWorkflow(t, f)
	if changed {
		if err := os.WriteFile(filepath.Join(root, "a"), []byte("B broke A's contract\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h}, w); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(r.Origin)
	if err != nil {
		t.Fatal(err)
	}
	var origin struct {
		PassedBeforePatch []string `json:"passed_before_patch"`
	}
	if err = json.Unmarshal(body, &origin); err != nil {
		t.Fatal(err)
	}
	var want []string
	if changed {
		want = []string{"a", "legacy"}
	}
	if !reflect.DeepEqual(origin.PassedBeforePatch, want) {
		t.Fatalf("earlier passes: got %v, want %v", origin.PassedBeforePatch, want)
	}
}

func passedPatchWorkflow(t *testing.T, f *patchFixture) *wf.Workflow {
	t.Helper()
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	// Round-trip the persisted plan: template keys are intentionally private.
	const plan = `{"exact":true,"entries":[{"plan_path":"a","name":"publish","source_scope":"main"},{"plan_path":"b","source_scope":"main"},{"plan_path":"pin","source_scope":"none"},{"plan_path":"no-source","source_scope":"none"},{"plan_path":"legacy"},{"plan_path":"future","source_scope":"main"}]}`
	if err = json.Unmarshal([]byte(plan), &r.Admission.Plan); err != nil {
		t.Fatal(err)
	}
	f.runs.SeedRun(r)
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "workflow"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{}}}
	for _, e := range r.Admission.Plan.Entries {
		if e.Path == "future" {
			continue
		}
		phase := wf.NodeSucceeded
		if e.Path == "b" {
			phase = wf.NodeRunning
		}
		w.Status.Nodes[e.Path] = wf.NodeStatus{ID: e.Path, Name: "workflow." + e.Path, TemplateName: "leaf", Type: wf.NodeTypePod, Phase: phase}
	}
	return w
}

func TestHeldPatchReservedCheckpointDoesNotCountResume(t *testing.T) {
	f := newPatchFixture(t)
	r, err := f.runs.Run(t.Context(), f.binding.RunID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Step: "b", NodeID: "b", PodUID: "uid-b", Kind: "cycle", Revision: r.Revision, Cycle: &stateport.AssistCycleChange{Operation: "reserve", NativeUID: "native", Generation: 1}}
	if err = f.runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err != nil {
		t.Fatal(err)
	}
	cycle, err := f.runs.AssistCycle(t.Context(), q)
	if err != nil || cycle.Actor != "" {
		t.Fatal("reservation claimed intervention", cycle, err)
	}
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: r.ID, Step: "b", NodeID: "b", PodUID: "uid-b", Generation: 1}}
	p := patchCheckpoint{patch: model.AssistPatch{State: "sealed", Digest: strings.Repeat("a", 64), Files: []string{"a"}}, passed: []string{"a"}}
	if err = f.e.savePatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h}, cycle, p); err != nil {
		t.Fatal("reserved checkpoint needs native actor fallback", err)
	}
	r, err = f.runs.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	q.Revision, q.Cycle.Operation = r.Revision, "resume_refused"
	if err = f.runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, q); err != nil {
		t.Fatal(err)
	}
	r, err = f.runs.Run(t.Context(), r.ID)
	if err != nil || r.Assistance.Count != 0 || r.Assistance.Cycles[0].Actor != "" || !reflect.DeepEqual(r.Origin.PassedBeforePatch, []string{"a"}) {
		t.Fatal("refused resume counted or lost patch invalidation", r.Assistance, r.Origin, err)
	}
}
