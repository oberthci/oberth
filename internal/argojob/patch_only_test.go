package argojob

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
)

func patchOnlyOwner(t *testing.T) *holdOwner {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("C a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := newHoldTestClock()
	r := holdRuntime{root: t.TempDir(), sourceRoot: root, env: func(k string) string {
		if k == "OBERTH_HOLD_PATCH_ONLY" || k == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return ""
	}, now: c.Now, after: c.After, streams: HoldIO{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard}}
	r.submittedRoot = submittedTestRoot(t, root)
	return newHoldOwner(t.Context(), r, holdConfig{uid: "uid", ttl: 20 * time.Minute, notice: 20 * time.Minute, patchOnly: true}, 7)
}

func TestPatchOnlyHelperBoundary(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	for _, op := range []string{"exec", "rehydrate"} {
		f := o.replyLocked(holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "check", Op: op, Argv: []string{"cat", "/cache/private"}})
		if f.Type != "refused" || f.Reason != "patch-only hold: exec disabled" {
			t.Fatal(op, f)
		}
	}
	// Secret-bearing files written by the failed command are never captured.
	canary := "secret-output-canary"
	if err := os.WriteFile(filepath.Join(o.sourceRoot(), "secret-output"), []byte(canary), 0600); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"preview", "capture"} {
		v, err := o.patchValue(t.Context(), op)
		if err != nil || len(v.(assistpatch.Capture).Changes) != 0 {
			t.Fatal("runtime files entered submitted patch", v, err)
		}
	}
	checkPatchOnlySubmission(t, o)
}

func checkPatchOnlySubmission(t *testing.T, o *holdOwner) {
	t.Helper()
	o.unseal()
	patch := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-C a\n+fixed\n"
	submission, err := assistpatch.ParseSubmission(t.Context(), patch)
	if err != nil {
		t.Fatal(err)
	}
	c, err := submission.Capture(t.Context(), map[string]assistpatch.File{"a": {Data: []byte("C a\n")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = o.applySubmission(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	o.unseal()
	v, err := o.patchValue(t.Context(), "capture")
	if err != nil || string(v.(assistpatch.Capture).Changes["a"].File.Data) != "fixed\n" || len(v.(assistpatch.Capture).Changes) != 1 {
		t.Fatal(v, err)
	}
	if f := o.checkRerun(t.Context()); f != nil {
		t.Fatal(f)
	}
}

func TestPatchOnlyPlainRerunAndSourceGuard(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	if o.sourceUnsealed() {
		t.Fatal("empty patch-only hold requires source capture")
	}

	if _, err := o.patchValue(t.Context(), "capture"); err != nil {
		t.Fatal(err)
	}
	if f := o.checkRerun(t.Context()); f != nil {
		t.Fatal("plain rerun refused", f)
	}
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: assistpatch.File{Data: []byte("C a\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed\n")}}}}
	o.unseal()
	if err := o.applySubmission(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.sourceRoot(), "a"), []byte("changed after submission\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if f := o.checkRerun(t.Context()); f == nil || f.Refusal != "hold_source_changed" {
		t.Fatal("changed submitted source dispatched", f)
	}
}

func TestPatchOnlyCaptureAcceptance(t *testing.T) {
	o := patchOnlyOwner(t)
	defer o.close()
	checkPatchOnlySubmission(t, o)
	o.acceptCapture()
	if o.captured || len(o.candidate.Changes) != 0 {
		t.Fatal("accepted submission stayed pending")
	}
}

func TestPatchOnlySubmissionMustSurviveFold(t *testing.T) {
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"new": {File: assistpatch.File{Data: []byte("submitted\n")}}}}
	next := assistpatch.Empty()
	if submittedMatchesFold(c, next, nil) {
		t.Fatal("ignored submission accepted")
	}
	next.Overlay["new"] = c.Changes["new"].File
	if !submittedMatchesFold(c, next, nil) {
		t.Fatal("included submission refused")
	}
}

func TestPatchOnlyTemplateAggregation(t *testing.T) {
	p := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Template: "leaf", HoldEligible: true}, {Template: "leaf", HoldEligible: true, HoldPatchOnly: "reads a secret"}}}
	e, ok := planTemplate(p, "leaf")
	if !ok || !e.HoldEligible || e.HoldPatchOnly != "reads a secret" {
		t.Fatal(e, ok)
	}
	p.Entries[0].HoldEligible = false
	e, ok = planTemplate(p, "leaf")
	if !ok || e.HoldEligible {
		t.Fatal("restricted mode overrode unsafe use", e, ok)
	}
}

func TestPatchOnlyConfigurationSurvivesStatusSnapshot(t *testing.T) {
	values := map[string]string{"OBERTH_HOLD_ATTEMPT": "0", "OBERTH_HOLD_LIMIT": "0", "OBERTH_HOLD_TTL": "1200", "OBERTH_HOLD_NOTICE_TTL": "1200", "OBERTH_HOLD_POD_UID": "uid", "OBERTH_HOLD_PROTOCOL": "3", "OBERTH_HOLD_PATCH_ONLY": "1"}
	r := holdRuntime{env: func(k string) string { return values[k] }}
	config, err := r.configuration()
	if err != nil || !config.patchOnly {
		t.Fatal(config, err)
	}
	o := patchOnlyOwner(t)
	defer o.close()
	o.publishStatusLocked(true)
	snapshot := o.scanStatus.Load()
	if snapshot.runtime.env != nil {
		t.Fatal("status snapshot unexpectedly retained runtime environment")
	}
	frame := snapshot.replyLocked(holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "check", Op: "exec", Argv: []string{"true"}})
	if frame.Type != "refused" || frame.Reason != "patch-only hold: exec disabled" {
		t.Fatal("snapshot lost restricted mode", frame)
	}
}

func submittedTestRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := assistpatch.OpenSubmittedRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}
