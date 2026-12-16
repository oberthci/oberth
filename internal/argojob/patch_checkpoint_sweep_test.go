package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestAssistCheckpointStartupReclaimsCapacity(t *testing.T) {
	f, directory := checkpointFixture(t)
	path := filepath.Join(directory, sourcecontract.Digest([]byte("patch-run"))+".json")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var records []assistpatch.Recovery
	if err := json.Unmarshal(body, &records); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 255; i++ {
		run := fmt.Sprintf("purged-%d", i)
		records[0].Manifest.Run = run
		body, err := json.Marshal(records)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, sourcecontract.Digest([]byte(run))+".json"), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, ".checkpoint-crashed"), []byte("unpublished"), 0600); err != nil {
		t.Fatal(err)
	}
	f.e = newTestExecutor(t, f.e.config)
	if err := f.e.sweepCheckpoints(t.Context()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("startup retained abandoned checkpoints: count=%d error=%v", len(entries), err)
	}
	f.deliver(t, "next") // The live durable head still authorizes the exact overlay.
	records[0].Manifest.Run = "new-run"
	if err := f.e.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), records[0]); err != nil {
		t.Fatal("startup did not free checkpoint capacity", err)
	}
}

type checkpointWorkflow struct {
	Workflows
	object *wf.Workflow
	err    error
}

func (w checkpointWorkflow) Get(context.Context, string, meta.GetOptions) (*wf.Workflow, error) {
	return w.object, w.err
}

func TestAssistCheckpointStartupRetention(t *testing.T) {
	for _, mode := range []string{"pending", "historical", "collected", "absent", "replaced", "native-error", "store-error"} {
		t.Run(mode, func(t *testing.T) { checkpointStartupRetention(t, mode) })
	}
}

func checkpointStartupRetention(t *testing.T, mode string) {
	t.Helper()
	f, directory := retainedCheckpointFixture(t)
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	// Unsealed checkpoints still follow their native owner's collection lifetime.
	r.Status, r.Assistance.Count = stepmodel.RunPassed, 0
	r.Assistance.Patch.State = "none"
	f.runs.SeedRun(r)
	if mode == "store-error" {
		f.e.config.Runs = checkpointReadFailure{f.runs}
	}
	f.e.config.Workflows = checkpointStartupNative(mode)
	f.e.config.Now = func() time.Time { return time.Unix(100, 0) }
	f.e = newTestExecutor(t, f.e.config)
	if err := f.e.recover(t.Context()); err != nil {
		t.Fatal("checkpoint failures blocked recovery", err)
	}
	err = f.e.sweepCheckpoints(t.Context())
	wantError := mode == "native-error" || mode == "store-error"
	if (err != nil) != wantError {
		t.Fatal("startup failed to preserve lookup failure", err)
	}
	entries, err := os.ReadDir(directory)
	keep := mode == "pending" || mode == "historical" || wantError
	if err != nil || (len(entries) == 1) != keep {
		t.Fatal("startup checkpoint retention", entries, err)
	}
}

func checkpointStartupNative(mode string) checkpointWorkflow {
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "workflow", UID: "native", Labels: map[string]string{nativebinding.EngineLabel: nativebinding.EngineValue}, Finalizers: []string{nativebinding.RecordFinalizer}}, Spec: wf.WorkflowSpec{TTLStrategy: &wf.TTLStrategy{}}, Status: wf.WorkflowStatus{Phase: wf.WorkflowSucceeded}}
	native := checkpointWorkflow{object: w}
	switch mode {
	case "historical":
		w.Spec.TTLStrategy, w.Finalizers = nil, nil
	case "collected":
		w.Finalizers = nil
	case "absent":
		native.object = nil
		native.err = apierrors.NewNotFound(schema.GroupResource{Resource: "workflows"}, w.Name)
	case "replaced":
		w.UID = "replacement"
	case "native-error":
		native.err = errors.New("native read unavailable")
	}
	return native
}

type checkpointReadFailure struct{ checkpointRuns }

func (checkpointReadFailure) Run(context.Context, string) (stateport.Run, error) {
	return stateport.Run{}, errors.New("run read unavailable")
}
