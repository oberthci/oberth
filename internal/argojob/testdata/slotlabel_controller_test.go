package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/util"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Exercise processNextItem's real throttler refusal before operating the saved
// Pending child. No cluster or wall-clock race is needed to reproduce the loss.
func TestOberthScheduledChildRunSlot(t *testing.T) {
	t.Setenv("INFORMER_WRITE_BACK", "true")
	dir := os.Getenv("OBERTH_SLOTLABEL_CASES")
	raw, err := os.ReadFile(filepath.Join(dir, "child.json"))
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err = json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	sa := defaultServiceAccount.DeepCopy()
	sa.Namespace = w.Namespace
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, sa, func(c *WorkflowController) { c.Config.Parallelism = 1 })
	defer cancel()
	key := w.Namespace + "/" + w.Name
	c.throttler.Add(w.Namespace+"/occupant", 0, w.CreationTimestamp.Time)
	if !c.processNextItem(ctx) {
		t.Fatal("controller stopped before child arrival")
	}
	if _, err := c.wfclientset.ArgoprojV1alpha1().Workflows(w.Namespace).Create(ctx, &w, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	un, err := util.ToUnstructured(&w)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.wfInformer.GetIndexer().Add(un); err != nil {
		t.Fatal(err)
	}
	c.throttler.Add(key, 0, w.CreationTimestamp.Time)
	c.wfQueue.Add(key)
	if !c.processNextItem(ctx) {
		t.Fatal("controller stopped")
	}
	pending, err := c.wfclientset.ArgoprojV1alpha1().Workflows(w.Namespace).Get(ctx, w.Name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if pending.Status.Phase != wf.WorkflowPending || pending.Labels["oberth.ci/run"] != "" || pending.Annotations["workflows.argoproj.io/pod-name-format"] != "" {
		t.Fatal("parallel limit did not persist unlabelled Pending child", pending.Status, pending.Labels)
	}
	if !slices.Contains(pending.Finalizers, "oberth.ci/run-record") || pending.Annotations["oberth.ci/admission"] != w.Annotations["oberth.ci/admission"] {
		t.Fatal("CronWorkflow conversion lost finalizer or admission metadata")
	}
	slotlabelWrite(t, dir, "pending.json", pending)
	c.throttler.Remove(w.Namespace + "/occupant")
	if !c.throttler.Admit(key) {
		t.Fatal("child did not acquire freed slot")
	}
	woc := newWorkflowOperationCtx(ctx, pending, c)
	woc.operate(ctx)
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 1 {
		t.Fatal("controller did not start child Pod", err, woc.wf.Status)
	}
	if woc.wf.Labels["oberth.ci/run"] != "" || woc.wf.Annotations["workflows.argoproj.io/pod-name-format"] != "" {
		t.Fatal("fixture did not reproduce skipped labelsFrom")
	}
	slotlabelWrite(t, dir, "running.json", woc.wf)
	slotlabelWrite(t, dir, "pod.json", &pods.Items[0])
	// A child never postponed still gets its dynamic label through native Argo.
	fresh := w.DeepCopy()
	fresh.Name += "0"
	fresh.UID = "fresh-child"
	fresh.Status = wf.WorkflowStatus{}
	if _, err := c.wfclientset.ArgoprojV1alpha1().Workflows(fresh.Namespace).Create(ctx, fresh, meta.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	freshOp := newWorkflowOperationCtx(ctx, fresh, c)
	freshOp.operate(ctx)
	if freshOp.wf.Labels["oberth.ci/run"] != fresh.Name || freshOp.wf.Annotations["workflows.argoproj.io/pod-name-format"] == "" {
		t.Fatal("ordinary controller metadata path changed")
	}
}

func slotlabelWrite(t *testing.T, dir, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, name), raw, 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
}
