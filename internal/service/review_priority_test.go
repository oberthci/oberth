package service_test

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestReviewMissingPriorityPreservesInfrastructureIssueScope(t *testing.T) {
	for _, trigger := range []model.RunTrigger{model.TriggerBranch, model.TriggerSchedule} {
		t.Run(string(trigger), func(t *testing.T) { checkMissingPriorityIssueScope(t, trigger) })
	}
}

func checkMissingPriorityIssueScope(t *testing.T, trigger model.RunTrigger) {
	t.Helper()
	f := setup(t)
	r := seedCI(f, runID, "refs/heads/main", trigger)
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "review-workflow", Namespace: "ci", UID: "review-uid"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "build", Container: &core.Container{}}}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowFailed, Nodes: wf.Nodes{"node": {ID: "node", Name: "review-workflow.build", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeError, Message: `pods "step" is forbidden: no PriorityClass with name fast was found`, StartedAt: meta.NewTime(at()), FinishedAt: meta.NewTime(at())}}}}
	out, err := argojob.Project(t.Context(), argojob.Projection{RunID: r.ID, Workflow: w, Plan: r.Admission.Plan})
	if err != nil || out.Failure == nil {
		t.Fatalf("projection: %v %+v", err, out)
	}
	if out.Failure.Class != stepmodel.FailureInfrastructure {
		t.Errorf("missing PriorityClass changed owner: got %s, want infrastructure", out.Failure.Class)
	}
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: out.Status, Reason: out.Reason, Detail: out.Detail, Failure: out.Failure}); err != nil {
		t.Fatal(err)
	}
	if rows := ciIssues(t, f); len(rows) != 0 {
		t.Errorf("cluster configuration failure created %d author CI issue(s)", len(rows))
	}
}
