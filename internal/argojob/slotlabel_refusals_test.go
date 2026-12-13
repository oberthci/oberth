package argojob_test

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	core "k8s.io/api/core/v1"
	"testing"
)

func TestScheduledMetadataPendingPreservesNodeRefusals(t *testing.T) {
	for name, change := range map[string]func(*wf.Workflow, *core.Pod){
		"node_name":      func(_ *wf.Workflow, p *core.Pod) { p.Annotations["workflows.argoproj.io/node-name"] = "foreign" },
		"pod_namespace":  func(_ *wf.Workflow, p *core.Pod) { p.Namespace = "foreign" },
		"workflow_label": func(_ *wf.Workflow, p *core.Pod) { p.Labels["workflows.argoproj.io/workflow"] = "foreign" },
		"node_type": func(w *wf.Workflow, _ *core.Pod) {
			n := w.Status.Nodes["one"]
			n.Type = wf.NodeTypeDAG
			w.Status.Nodes["one"] = n
		},
		"run_annotation": func(w *wf.Workflow, _ *core.Pod) { w.Annotations[nativebinding.RunIDAnnotation] = "foreign" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newChildFixture(t)
			f.child.Status.Phase = wf.WorkflowRunning
			n := nativeNode("one", ".build", wf.NodeRunning, 1)
			n.Name = f.child.Name + ".build"
			f.child.Status.Nodes = wf.Nodes{n.ID: n}
			p := receiptPod(f.child, n, "secret")
			f.child.Labels[nativebinding.RunLabel] = f.child.Name
			change(f.child, p)
			if _, err := argojob.DeliveryIdentity(f.child, p); err == nil || !publicerr.Permanent(err) {
				t.Fatalf("labelled control did not refuse: %v", err)
			}
			delete(f.child.Labels, nativebinding.RunLabel)
			r, err := argojob.DeliveryIdentity(f.child, p)
			if err == nil || !publicerr.Permanent(err) || r.RunID != "" {
				t.Fatalf("missing label masked permanent node/identity refusal: receipt=%+v err=%v", r, err)
			}
		})
	}
}
