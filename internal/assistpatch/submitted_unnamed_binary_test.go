package assistpatch

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

// Git reads a record after a lone "--- /dev/null" under the diff --git name
// and inflates it while parsing, so its size must be checked or refused first.
func TestBinarySubmissionUnnamedRecordRefusedBeforeGit(t *testing.T) {
	const marker = "GIT binary patch\n"
	raw, err := Diff(nil, map[string]File{"a": {Data: []byte("\x00repair")}})
	if err != nil {
		t.Fatal(err)
	}
	patch := string(raw)
	if strings.Count(patch, marker) != 1 {
		t.Fatal("fixture has no single binary record", patch)
	}
	if s, err := ParseSubmission(t.Context(), patch); err != nil || len(s.sizes["a"]) != 1 {
		t.Fatal("plain binary record not counted", s.sizes, err)
	}
	named := strings.Replace(patch, marker, "--- /dev/null\n+++ b/a\n"+marker, 1)
	if s, err := ParseSubmission(t.Context(), named); err != nil || len(s.sizes["a"]) != 1 {
		t.Fatal("named binary record not counted", s.sizes, err)
	}
	unnamed := strings.Replace(patch, marker, "--- /dev/null\n"+marker, 1)
	if _, err := submittedSizes(unnamed); err == nil || publicerr.Classify(err).Reason() != "invalid source patch" {
		t.Fatal("unnamed binary record skipped the size check", err)
	}
}
