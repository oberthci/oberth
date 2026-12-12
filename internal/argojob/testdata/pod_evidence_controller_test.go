package controller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/argoproj/argo-workflows/v4/config"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
)

func TestOberthPodEvidencePods(t *testing.T) {
	for _, kind := range []string{"unarmed", "default", "explicit", "mixed", "source", "artifacts"} {
		t.Run(kind, func(t *testing.T) { renderPodEvidencePods(t, kind) })
	}
}

func renderPodEvidencePods(t *testing.T, kind string) {
	t.Helper()
	directory := os.Getenv("OBERTH_POD_EVIDENCE_CASES")
	raw, err := os.ReadFile(filepath.Join(directory, kind+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var w wf.Workflow
	if err = json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	w.Name, w.Namespace = "pod-evidence", "default"
	w.UID = "e615a690-6c8c-4c7f-aa79-e615a6906c8c"
	sa := defaultServiceAccount.DeepCopy()
	sa.Name = w.Spec.Executor.ServiceAccountName
	ctx := logging.TestContext(t.Context())
	cancel, c := newController(ctx, &w, sa, defaultServiceAccount, func(c *WorkflowController) {
		c.Config.Executor = c.Config.GetExecutor()
		c.Config.Executor.SecurityContext = common.MinimalCtrSC()
		c.Config.MainContainer = &core.Container{SecurityContext: common.MinimalCtrSC()}
		c.Config.ArtifactDrivers = []config.ArtifactDriver{{Name: "oberth", Image: "source-image"}}
		c.Config.Images["source-image"] = config.Image{Entrypoint: []string{"/usr/local/bin/oberth-source-plugin"}}
		c.eventRecorderManager = &testEventRecorderManager{eventRecorder: record.NewFakeRecorder(100)}
	})
	defer cancel()
	woc := newWorkflowOperationCtx(ctx, &w, c)
	woc.operate(ctx)
	pods, err := c.kubeclientset.CoreV1().Pods(w.Namespace).List(ctx, meta.ListOptions{})
	want := 1
	if kind == "mixed" {
		want = 2
	}
	if err != nil || len(pods.Items) != want {
		t.Fatalf("native Pod creation: got %d, want %d; status=%+v error=%v", len(pods.Items), want, woc.wf.Status, err)
	}
	raw, err = json.Marshal(pods)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(directory, kind+".pods.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
