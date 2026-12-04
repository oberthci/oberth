package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestInPodWindowLetsWorkflowExitHoldsAct(t *testing.T) {
	for name, want := range map[string]bool{
		"wf.onExit[0].probe": true,
		"wf.onExit.probe":    true,
		"wf.onExit":          true,
		"wf.onExitish":       false,
		"wf[0].build":        false,
		"wf.build.onExit":    false,
	} {
		w := &wf.Workflow{}
		w.Name = "wf"
		w.Status.Phase = wf.WorkflowRunning
		w.Status.Nodes = wf.Nodes{
			"exit": {ID: "exit", Name: "wf.onExit", Phase: wf.NodeRunning},
			"held": {ID: "held", Name: name, Phase: wf.NodeRunning},
		}
		if got := inWorkflowExit(w, "held"); got != want {
			t.Fatalf("%s: inWorkflowExit = %v, want %v", name, got, want)
		}
		err := inPodWindow(w, nil, model.LiveHold{HeldNotice: model.HeldNotice{NodeID: "held"}})
		exitRefused := err != nil && publicerr.Classify(err).Detail == "Workflow exit handler has started"
		if exitRefused == want {
			t.Fatalf("%s: exit fence refused=%v (%v)", name, exitRefused, err)
		}
	}
}
