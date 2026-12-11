package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

// The admission plan allows inspection; only the live helper reports timeout.
func TestTimeoutHoldReceiptSelectsSubmission(t *testing.T) {
	f, _ := patchNative(t)
	transport := &submittedPatchTransport{f: f}
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		var status bytes.Buffer
		copy := q
		copy.Err = &status
		err := transport.exec(ctx, copy)
		_, writeErr := fmt.Fprint(q.Err, strings.Replace(status.String(), `"t":`, `"reason":"patch-only hold","t":`, 1))
		if err != nil {
			return err
		}
		return writeErr
	}
	e := argojob.New(f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	raw, _ := json.Marshal(rows[0])
	if strings.Contains(string(raw), `"patch_only"`) {
		t.Fatal("internal timeout mode leaked to public JSON", string(raw))
	}
	audited := false
	_, err = e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"true"}, Timeout: time.Second, BeforeExec: func(context.Context) error { audited = true; return nil }})
	if err == nil || audited || publicerr.Classify(err).Reason() != "patch-only hold: exec disabled" {
		t.Fatal("timeout exec reached audit", err, audited)
	}
	f.request.Patch = "diff --git a/review.txt b/review.txt\nnew file mode 100644\n--- /dev/null\n+++ b/review.txt\n@@ -0,0 +1 @@\n+submitted fix\n"
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	current, err := f.config.Runs.(*statefake.Runs).Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if !transport.applied || f.dispatches != 1 || current.Assistance.Count != 1 || !current.Origin.HasAssistance() || f.pods.Deletes != 0 {
		t.Fatal("timeout patch lost same-Pod assist exclusion", transport.applied, f.dispatches, current.Origin, current.Assistance)
	}
}

func TestTimeoutHoldDefaultArming(t *testing.T) {
	for _, kind := range []string{"container", "script", "inherited", "workflow", "timeout", "inherited timeout"} {
		t.Run(kind, func(t *testing.T) { checkTimeoutHoldDefaultArming(t, kind) })
	}
}
func checkTimeoutHoldDefaultArming(t *testing.T, kind string) {
	got := prepareDeadlineHold(t, deadlineHoldWorkflow(kind, 60)).View().Workflow
	leaf := got.Spec.Templates[0]
	found := holdCommandDeadline(leaf)
	switch kind {
	case "container", "script", "inherited":
		if found != "60" || leaf.ActiveDeadlineSeconds != nil {
			t.Fatal("native deadline still kills helper", found, leaf.ActiveDeadlineSeconds)
		}
		if got.Spec.TemplateDefaults != nil && got.Spec.TemplateDefaults.ActiveDeadlineSeconds != nil {
			t.Fatal("deadline default still kills helper")
		}
	default:
		if found != "" {
			t.Fatal("outer deadline moved", found)
		}
	}
}

// A supplied client flag never enables a patch-only submission on a normal hold:
// HoldResume overwrites it from a freshly queried helper before accepting bytes.
func TestTimeoutHoldForgedReceiptRefused(t *testing.T) {
	f, e := patchNative(t)
	raw, _ := json.Marshal(f.request.Hold)
	raw = bytes.Replace(raw, []byte(`{`), []byte(`{"patch_only":true,`), 1)
	var forged model.LiveHold
	compositionOK(t, json.Unmarshal(raw, &forged))
	f.request.Hold = forged
	f.request.Hold.PatchOnly = true // An internal caller is not the helper authority either.
	f.request.Patch = "diff --git a/review.txt b/review.txt\nnew file mode 100644\n--- /dev/null\n+++ b/review.txt\n@@ -0,0 +1 @@\n+fix\n"
	err := e.HoldResume(t.Context(), f.request)
	if err == nil || publicerr.Classify(err).Reason() != "patch requires a patch-only hold" || f.dispatches != 0 {
		t.Fatal("client mode authorized submission", err, f.dispatches)
	}
}
