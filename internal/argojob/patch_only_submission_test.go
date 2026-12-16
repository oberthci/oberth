package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

func TestPatchOnlyResumeSubmission(t *testing.T) {
	for _, reason := range []admissioncontract.HoldRefusal{"", "shared storage", "reads a secret"} {
		t.Run(string(reason), func(t *testing.T) { checkPatchOnlyResumeSubmission(t, reason) })
	}
}

func checkPatchOnlyResumeSubmission(t *testing.T, reason admissioncontract.HoldRefusal) {
	t.Helper()
	f, _ := patchNative(t)
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[0].HoldPatchOnly = reason
	r.Admission.Plan.Entries[0].SecretRoute = reason == "reads a secret"
	runs.SeedRun(r)
	transport := &submittedPatchTransport{f: f}
	f.pods.ExecFunc = transport.exec
	f.request.Patch = "diff --git a/review.txt b/review.txt\nnew file mode 100644\n--- /dev/null\n+++ b/review.txt\n@@ -0,0 +1 @@\n+submitted fix\n"
	native := newTestExecutor(t, f.config)
	if err := native.HoldResume(t.Context(), f.request); err != nil {
		t.Fatal(err)
	}
	if !transport.applied || string(transport.capture.Changes["review.txt"].File.Data) != "submitted fix\n" || f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("submission did not reach same Pod", transport.capture, transport.applied, f.dispatches, f.pods.Deletes)
	}
	current, err := runs.Run(t.Context(), r.ID)
	compositionOK(t, err)
	if current.Assistance.Patch.State != "sealed" || len(current.Assistance.Patch.Files) != 1 || current.Assistance.Count != 1 {
		t.Fatal("submitted source lost checkpoint or exclusion", current.Assistance)
	}
}

type submittedPatchTransport struct {
	f           *liveResumeFixture
	capture     assistpatch.Capture
	applied     bool
	independent bool
}

func (p *submittedPatchTransport) exec(ctx context.Context, q argojob.ExecRequest) error {
	op := q.Command[1]
	switch op {
	case "apply":
		if err := json.NewDecoder(q.In).Decode(&p.capture); err != nil {
			return err
		}
		p.applied = true
		if p.independent {
			p.capture.Changes["independent.txt"] = assistpatch.Change{File: assistpatch.File{Data: []byte("local edit\n")}}
		}
	case "preview", "capture":
		if err := json.NewEncoder(q.Out).Encode(p.capture); err != nil {
			return err
		}
	case "unseal":
	default:
		return p.f.transport(ctx, q)
	}
	generation, id := frameIdentity(q.Command)
	_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
	return json.NewEncoder(q.Err).Encode(map[string]any{"t": "exit", "generation": generation, "operation_id": id})
}

func TestPatchOnlyExecRefusedBeforeAudit(t *testing.T) {
	f, _ := patchNative(t)
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	r.Admission.Plan.Entries[0].HoldPatchOnly = "shared storage"
	runs.SeedRun(r)
	called := false
	_, err = newTestExecutor(t, f.config).HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"cat", "/cache/private"}, Timeout: time.Second, BeforeExec: func(context.Context) error { called = true; return nil }})
	if err == nil || called || publicerr.Classify(err).Reason() != "patch-only hold: exec disabled" {
		t.Fatal("restricted exec reached audit/dispatch", err, called)
	}
}
