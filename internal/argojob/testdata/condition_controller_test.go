package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestOberthConditionedChildPods(t *testing.T) {
	parent, decision := conditionWorkflow(t, "parent.json"), conditionWorkflow(t, "decision.json")
	parent.Name, parent.Namespace = "condition-child", "default"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = parent.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, parent, sa, defaultServiceAccount)
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, parent, c)
	woc.operate(ctx)
	pods, err := c.kubeclientset.CoreV1().Pods(parent.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 0 {
		t.Fatal("suspended child started Pods", err)
	}
	woc.wf.Spec = *decision.Spec.DeepCopy()
	woc = newWorkflowOperationCtx(ctx, woc.wf, c)
	woc.operate(ctx)
	pods, err = c.kubeclientset.CoreV1().Pods(parent.Namespace).List(ctx, meta.ListOptions{})
	if err != nil || len(pods.Items) != 2 {
		t.Fatal("decided child did not start both Pods", woc.wf.Status, err)
	}
	want := decision.Spec.Templates[1].ServiceAccountName
	if want == parent.Spec.Templates[1].ServiceAccountName {
		t.Fatal("fixture did not separate principals")
	}
	found := false
	for _, pod := range pods.Items {
		if strings.HasPrefix(pod.Spec.ServiceAccountName, "oberth-step-default-") {
			found = pod.Spec.ServiceAccountName == want
		}
	}
	if !found {
		t.Fatal("native child lost its decided store principal")
	}
}

func conditionWorkflow(t *testing.T, name string) *wf.Workflow {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(os.Getenv("OBERTH_CONDITION_CASES"), name))
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return &w
}
