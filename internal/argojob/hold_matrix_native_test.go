package argojob

import (
	"reflect"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestHeldMatrixPinnedNativeRetry(t *testing.T) {
	ctx := logging.WithLogger(t.Context(), retryLogger{})
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "matrix"}, Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{
		"matrix": {ID: "matrix", Name: "matrix", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning, Children: []string{"failed", "a", "b", "c"}},
		"failed": {ID: "failed", Name: "matrix.failed", Type: wf.NodeTypePod, BoundaryID: "matrix", Phase: wf.NodeFailed},
		"a":      {ID: "a", Name: "matrix.a", Type: wf.NodeTypePod, BoundaryID: "matrix", Phase: wf.NodeRunning},
		"b":      {ID: "b", Name: "matrix.b", Type: wf.NodeTypePod, BoundaryID: "matrix", Phase: wf.NodeRunning},
		"c":      {ID: "c", Name: "matrix.c", Type: wf.NodeTypePod, BoundaryID: "matrix", Phase: wf.NodeRunning},
	}}}
	before := w.DeepCopy()
	out, pods, err := argoutil.FormulateRetryWorkflow(ctx, w, false, "", nil)
	if err == nil || err.Error() != "Cannot retry a workflow in phase Running" || out != nil || len(pods) != 0 {
		t.Fatal("pinned native retry accepted a Running matrix", out, pods, err)
	}
	if !reflect.DeepEqual(w, before) {
		t.Fatal("refused native retry changed the workflow")
	}
	checkCompletedMatrixRetry(t, w)
}

func checkCompletedMatrixRetry(t *testing.T, w *wf.Workflow) {
	t.Helper()
	ctx := logging.WithLogger(t.Context(), retryLogger{})
	// Control: the same graph after its siblings finish keeps their success.
	w.Status.Phase = wf.WorkflowFailed
	for id, n := range w.Status.Nodes {
		if id == "matrix" {
			n.Phase = wf.NodeFailed
		} else if id != "failed" {
			n.Phase = wf.NodeSucceeded
		}
		w.Status.Nodes[id] = n
	}
	out, pods, err := argoutil.FormulateRetryWorkflow(ctx, w, false, "", nil)
	if err != nil || out == nil || len(pods) != 1 || len(out.Status.Nodes) != 4 {
		t.Fatal("completed matrix native retry failed", out, pods, err)
	}
	if _, exists := out.Status.Nodes["failed"]; exists {
		t.Fatal("native retry retained the failed cell")
	}
	for _, id := range []string{"a", "b", "c"} {
		if out.Status.Nodes[id].Phase != wf.NodeSucceeded {
			t.Fatal("native retry reset a successful sibling", id, out.Status.Nodes)
		}
	}
}
