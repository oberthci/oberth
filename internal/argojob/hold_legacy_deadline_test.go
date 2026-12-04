package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestLegacyHelperDeadlineReserveAcrossGenerations(t *testing.T) {
	start := time.Unix(100, 0)
	w := &wf.Workflow{Spec: wf.WorkflowSpec{ActiveDeadlineSeconds: new(int64(60))}, Status: wf.WorkflowStatus{StartedAt: meta.NewTime(start), Nodes: wf.Nodes{"held": {StartedAt: meta.NewTime(start)}}}}
	for _, generation := range []int64{1, 2, 5} {
		h := model.LiveHold{}
		h.NodeID, h.Generation, h.HeldSince = "held", generation, start.Add(40*time.Second)
		left, refused := inPodDeadline(w, nil, h, start.Add(50*time.Second))
		if left != 10000 || !refused {
			t.Fatalf("generation %d missing conservative reserve: %d %v", generation, left, refused)
		}
	}
}
