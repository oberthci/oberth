package argojob_test

import (
	"context"
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/cronsync"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestScheduledChildRetainsStoredPlanOrderWithoutReadmission(t *testing.T) {
	f := newChildFixture(t)
	// Freeze a valid DAG in the former expansion order: all nested work, then peer.
	f.config.Admit = func(_ context.Context, r cronsync.Preparation) (*admissioncontract.PreparedAdmission, error) {
		v := childAdmission(r)
		leaf := v.Workflow.Spec.Templates[0]
		leaf.Name = "leaf"
		v.Workflow.Spec.Templates = []wf.Template{
			{Name: "build", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "nested", Template: "nested"}, {Name: "peer", Template: "leaf"}}}},
			{Name: "nested", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "a", Template: "leaf"}}}, {Steps: []wf.WorkflowStep{{Name: "b", Template: "leaf"}}}}}, leaf,
		}
		v.Plan = admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "nested[0].a", Name: "a"}, {Path: "nested[1].b", Name: "b"}, {Path: "peer", Name: "peer"}}}
		var err error
		f.prepared, err = admissioncontract.Seal(v)
		return f.prepared, err
	}
	var err error
	f.syncer, err = cronsync.New(f.config)
	compositionOK(t, err)
	compositionOK(t, f.syncer.SyncAll(t.Context()))
	f.parent, err = f.native.Get(t.Context(), f.parent.Name, meta.GetOptions{})
	compositionOK(t, err)
	stored := f.prepared.View()
	f.child = f.fire(t)
	f.config.Admit = func(context.Context, cronsync.Preparation) (*admissioncontract.PreparedAdmission, error) {
		t.Fatal("stored schedule was re-admitted while adopting its child")
		return nil, nil
	}
	// Reconstruct the consumer as a server restart would, without reconciling YAML.
	f.syncer, err = cronsync.New(f.config)
	compositionOK(t, err)
	compositionOK(t, f.executor(t).RecordChildForTest(t.Context(), f.child))
	retained, err := f.s.Run(t.Context(), f.child.Name)
	compositionOK(t, err)
	if !reflect.DeepEqual(retained.Admission.Plan, stored.Plan) {
		t.Fatal("stored plan was recomputed or reordered", retained.Admission.Plan)
	}
	compositionOK(t, f.executor(t).RecordChildForTest(t.Context(), f.child))
}
