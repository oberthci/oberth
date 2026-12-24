package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func workspaceNodes(names ...string) []*core.Node {
	var nodes []*core.Node
	for _, name := range names {
		nodes = append(nodes, &core.Node{ObjectMeta: meta.ObjectMeta{Name: name}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("4")}}})
	}
	return nodes
}

func workspaceWorkflow() *wf.Workflow {
	w := workflow()
	w.Spec.VolumeClaimTemplates = []core.PersistentVolumeClaim{{ObjectMeta: meta.ObjectMeta{Name: "work"}, Spec: core.PersistentVolumeClaimSpec{AccessModes: []core.PersistentVolumeAccessMode{core.ReadWriteOnce}, Resources: core.VolumeResourceRequirements{Requests: core.ResourceList{core.ResourceStorage: resource.MustParse("1Gi")}}}}}
	w.Spec.Templates[0].Container.VolumeMounts = []core.VolumeMount{{Name: "work", MountPath: "/workspace"}}
	w.Spec.Templates[0].Container.Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("4")}
	return w
}

func placementResumeFixture(t *testing.T, previousNodes, currentNodes []*core.Node) (*fixture, *app.Submitter, *pushResumeNative, stateport.Run) {
	t.Helper()
	f := newFixture(t)
	w := workspaceWorkflow()
	addSource(w, sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main})
	f.setDocument(w)
	if previousNodes != nil {
		f.native.Hook.PlacementNodes = func() []*core.Node { return previousNodes }
	}
	previous := f.new(t)
	if _, err := previous.StartRun(t.Context(), startRequest("old", request())); err != nil {
		t.Fatal(err)
	}
	old, err := f.runs.Run(t.Context(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: old.ID, Revision: old.Revision, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	old, err = f.runs.Run(t.Context(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err = previous.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	n := &pushResumeNative{resumeNativeStub: resumeNativeStub{Native: f.native, runs: f.runs}}
	n.Hook.PlacementNodes = nil
	if currentNodes != nil {
		n.Hook.PlacementNodes = func() []*core.Node { return currentNodes }
	}
	f.d.Native = n
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		r, err := resolveStart(ctx, q)
		r.RunID = "r2"
		return r, err
	}}
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		if u.Resume {
			d.Resume = &old
		}
		return d, nil
	}
	current, err := app.New(f.d)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = current.Close(context.Background()) })
	return f, current, n, old
}

func checkPlacementResume(t *testing.T, action string, previousNodes, currentNodes []*core.Node) {
	t.Helper()
	f, current, n, old := placementResumeFixture(t, previousNodes, currentNodes)
	before, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	q := service.ResumeRequest{Run: old, Actor: request().Actor, ID: "resume", Commit: strings.Repeat("f", 40)}
	switch action {
	case "held commit":
		checkPlacementHeldCommit(t, current, n, q)
	case "resume":
		if _, err = current.ResumeRun(t.Context(), q); err != nil {
			t.Fatal("resume refused", err)
		}
	case "push resume":
		checkPlacementPushResume(t, current, f, old)
	}
	if action != "held commit" {
		checkPlacementSuccessor(t, f, n, old)
	}
	after, err := f.runs.Run(t.Context(), "r1")
	body, marshalErr := json.Marshal(after)
	if err != nil || marshalErr != nil || string(body) != string(before) {
		t.Fatal("predecessor changed", err, marshalErr)
	}
}

func checkPlacementHeldCommit(t *testing.T, s *app.Submitter, n *pushResumeNative, q service.ResumeRequest) {
	t.Helper()
	bindings, err := s.PrepareHeldCommit(t.Context(), q)
	if err != nil || len(bindings) != 1 || bindings[0].Revision.Commit != q.Commit || n.plans != 0 || n.applies != 0 {
		t.Fatal("held commit refused or dispatched work", bindings, err)
	}
}

func checkPlacementPushResume(t *testing.T, s *app.Submitter, f *fixture, old stateport.Run) {
	t.Helper()
	r := receive()
	r.ID, r.Source = "fix-push", f.source
	r.Updates[0].Resume = true
	r.Updates[0].PreviousSHA = old.ObjectSHA
	r.Updates[0].Request.RunID = "r2"
	r.Updates[0].Request.Ref.ObjectSHA = strings.Repeat("f", 40)
	r.Updates[0].Request.Ref.CommitSHA = strings.Repeat("f", 40)
	if _, err := s.Gate(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	out, err := s.Deliver(t.Context(), r)
	if err != nil || len(out.Outcomes) != 1 || out.Outcomes[0].Reason != "resumed; not evidence" {
		t.Fatal("push did not resume", out, err)
	}
}

func checkPlacementSuccessor(t *testing.T, f *fixture, n *pushResumeNative, old stateport.Run) {
	t.Helper()
	next, err := f.runs.Run(t.Context(), "r2")
	if err != nil || n.applies != 1 || f.creates.Load() != 1 || !reflect.DeepEqual(next.Admission.Workflow, old.Admission.Workflow) {
		t.Fatal("resume replaced admitted Workflow or created a full run", next.Admission.Workflow, err)
	}
}

func TestWorkspacePlacementRefusalAtPushBoundary(t *testing.T) {
	f := newFixture(t)
	w := workspaceWorkflow()
	w.Spec.Templates[0].Container.Resources.Requests[core.ResourceCPU] = resource.MustParse("5")
	f.setDocument(w)
	f.native.Hook.PlacementNodes = func() []*core.Node { return workspaceNodes("node-a") }
	s := f.new(t)
	r := receive()
	r.Source = f.source
	_, err := s.Gate(t.Context(), r)
	refusal := workspaceCapacityRefusal(t, err)
	problem := refusal.Problems[0]
	if problem.Code != "workspace_capacity" || problem.Path != `spec.templates["build"] (node-a: cpu 5 > 4 allocatable)` || problem.Reason != "no node fits workspace steps" || problem.Remedy != "Lower step requests or ask an administrator for a node that fits all steps." {
		t.Fatal(problem)
	}
	body, marshalErr := json.Marshal(publicerr.Classify(err))
	if marshalErr != nil || !strings.Contains(string(body), problem.Reason) || !strings.Contains(string(body), problem.Remedy) || strings.Contains(string(body), "dependency is available") {
		t.Fatal("public refusal lost cause or next move", string(body), marshalErr)
	}
	if f.creates.Load() != 0 || saved(f, r.ID) {
		t.Fatal("refused push accepted a run")
	}
}

func workspaceCapacityRefusal(t *testing.T, err error) *app.Refusal {
	t.Helper()
	var refusal *app.Refusal
	var authored *argoworkflow.AdmissionError
	if !errors.As(err, &refusal) || refusal.Code != "prepare" || !publicerr.Permanent(err) || !errors.As(err, &authored) || len(refusal.Problems) != 1 {
		t.Fatal("no-fit is not an admission refusal", err)
	}
	return refusal
}

func TestWorkspacePlacementMissingInventoryAtPushBoundary(t *testing.T) {
	for _, row := range []struct {
		name  string
		nodes []*core.Node
	}{
		{"empty inventory", []*core.Node{}},
		{"unhealthy cache omits evidence", nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newFixture(t)
			f.setDocument(workspaceWorkflow())
			f.native.Hook.PlacementNodes = func() []*core.Node { return row.nodes }
			s := f.new(t)
			r := receive()
			r.Source = f.source
			if _, err := s.Gate(t.Context(), r); err != nil {
				t.Fatal("missing evidence falsely refused as no-fit", err)
			}
			if _, err := s.Deliver(t.Context(), r); err != nil {
				t.Fatal(err)
			}
			run, err := f.runs.Run(t.Context(), "r1")
			if err != nil || run.Admission.Workflow.Spec.PodSpecPatch != "" || f.creates.Load() != 1 {
				t.Fatal("missing evidence constrained placement", run.Admission.Workflow, err)
			}
		})
	}
}
