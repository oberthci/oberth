package assistpatch

import (
	"bytes"
	"testing"
)

func TestBinaryModeOnlyPatchOmitsUnchangedBodies(t *testing.T) {
	data := []byte{0, 255, 1}
	base := map[string]File{"tool": {Data: data}}
	overlay := map[string]File{"tool": {Data: data, Exec: true}}
	patch, err := Diff(base, overlay)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(patch, []byte("GIT binary patch")) {
		t.Fatal("mode-only patch includes unchanged binary bodies")
	}
	checkBinarySubmission(t, patch, base, overlay)
}
