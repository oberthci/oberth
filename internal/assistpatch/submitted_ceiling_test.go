package assistpatch

import (
	"os/exec"
	"reflect"
	"testing"
)

func TestSubmittedPatchIgnoresParentRepository(t *testing.T) {
	s, err := ParseSubmission(t.Context(), sourceFix)
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	if output, err := exec.CommandContext(t.Context(), "git", "init", "--quiet", parent).CombinedOutput(); err != nil {
		t.Fatalf("initialize parent repository: %s: %v", output, err)
	}
	t.Setenv("TMPDIR", parent)
	t.Run("parse", func(t *testing.T) {
		parsed, err := ParseSubmission(t.Context(), sourceFix)
		if err != nil || !reflect.DeepEqual(parsed.Paths, []string{"a"}) {
			t.Fatal("parent repository changed patch parsing", parsed.Paths, err)
		}
	})
	t.Run("capture", func(t *testing.T) {
		c, err := s.Capture(t.Context(), map[string]File{"a": {Data: []byte("C a\n")}}, nil)
		if err != nil || string(c.Changes["a"].File.Data) != "fixed\n" {
			t.Fatal("parent repository changed patch application", c, err)
		}
	})
}
