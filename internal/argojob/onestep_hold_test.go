package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNamedRootFromStepRejectsSelf(t *testing.T) {
	for _, name := range []string{"work", "main"} {
		t.Run(name, func(t *testing.T) {
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "run"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{"run": {ID: "run", Name: "run", DisplayName: "different-display", TemplateName: name, Type: wf.NodeTypePod, Phase: wf.NodeRunning}}}}
			plan := admissioncontract.Plan{Exact: true, Entries: []admissioncontract.PlanEntry{{Path: "", Name: name, HoldArmed: true, HoldEligible: true}}}
			held := model.LiveHold{HeldNotice: model.HeldNotice{Step: "", NodeID: "run"}}
			out, pods, err := planFromStep(t.Context(), w, fromStepInput{plan: plan, hold: held, from: name})
			if out != nil || len(pods) != 0 || publicerr.Classify(err).Reason() != "upstream step is not a single pass" {
				t.Fatal("named root was not resolved to its native node", out, pods, err)
			}
		})
	}
}
