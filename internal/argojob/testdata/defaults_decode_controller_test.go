package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
)

func TestOberthDefaultsDecodePods(t *testing.T) {
	directory := os.Getenv("OBERTH_DEFAULTS_DECODE_CASES")
	for _, kind := range []string{"mounts", "env"} {
		for _, mode := range []string{"unarmed", "explicit"} {
			t.Run(kind+"-"+mode, func(t *testing.T) {
				raw, err := os.ReadFile(filepath.Join(directory, kind+"-"+mode+".json"))
				if err != nil {
					t.Fatal(err)
				}
				var w wf.Workflow
				if err = json.Unmarshal(raw, &w); err != nil {
					t.Fatal(err)
				}
				w.Namespace = "default"
				w.UID = "e615a690-6c8c-4c7f-aa79-e615a6906c8c"
				sa := defaultServiceAccount.DeepCopy()
				sa.Name = w.Spec.Executor.ServiceAccountName
				ctx := logging.TestContext(t.Context())
				cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
					c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(100)}
				})
				defer cancel()
				woc := newWorkflowOperationCtx(ctx, &w, c)
				woc.operate(ctx)
				pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
				if err != nil || len(pods.Items) != 1 {
					t.Fatalf("native Pod creation: %d status=%+v error=%v", len(pods.Items), woc.wf.Status, err)
				}
				raw, err = json.Marshal(pods)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(directory, kind+"-"+mode+".pods.json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
