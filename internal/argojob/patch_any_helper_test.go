package argojob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestExecHoldHelperSubmission(t *testing.T) {
	for _, localPath := range []string{"a", "b"} {
		t.Run(localPath, func(t *testing.T) {
			checkExecHoldHelperSubmission(t, localPath)
		})
	}
}

func checkExecHoldHelperSubmission(t *testing.T, localPath string) {
	t.Helper()
	o := execSubmissionOwner(t)
	defer o.close()
	if err := os.WriteFile(filepath.Join(o.sourceRoot(), localPath), []byte("local edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	submission, err := assistpatch.ParseSubmission(t.Context(), recoveryPatch)
	if err != nil {
		t.Fatal(err)
	}
	c, err := submission.Capture(t.Context(), map[string]assistpatch.File{"a": {Data: []byte("C a\n")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = o.applySubmission(t.Context(), &c)
	if localPath == "a" {
		if err == nil || publicerr.Classify(err).Reason() != "patch does not match source" {
			t.Fatal("conflicting submission changed refusal", err)
		}
		checkSubmittedFiles(t, o.sourceRoot(), map[string]string{"a": "local edit\n"})
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	checkSubmittedFiles(t, o.sourceRoot(), map[string]string{"a": "fixed\n", "b": "local edit\n"})
	value, err := o.patchValue(t.Context(), "capture")
	if err != nil || len(value.(assistpatch.Capture).Changes) != 2 {
		t.Fatal("capture lost submitted or local changes", value, err)
	}
	if refusal := o.checkRerun(t.Context()); refusal != nil {
		t.Fatal(refusal)
	}
}

func execSubmissionOwner(t *testing.T) *holdOwner {
	t.Helper()
	o := patchOnlyOwner(t)
	o.config.patchOnly = false
	manifest, err := assistpatch.Empty().Manifest("run", "base", "native", "uid").Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.runtime.root, assistpatch.ManifestFile), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	o.captureEntry(t.Context())
	return o
}

func TestExecHoldPreparesSubmittedRoot(t *testing.T) {
	r := holdRuntime{sourceRoot: t.TempDir(), env: func(k string) string {
		if k == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return ""
	}}
	if err := r.prepareSubmittedRoot(); err != nil {
		t.Fatal(err)
	}
	defer r.closeSubmittedRoot()
	if err := assistpatch.CheckSubmittedRoot(r.submittedRoot); err != nil {
		t.Fatal("normal hold did not bind delivered root", err)
	}
}
