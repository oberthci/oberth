package argojob_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestRunPatchReorderedReadmeIsMinimal(t *testing.T) {
	var first, second strings.Builder
	for i := 1; i <= 95; i++ {
		fmt.Fprintf(&first, "first section line %03d\n", i)
		fmt.Fprintf(&second, "second section line %03d\n", i)
	}
	for _, tc := range []struct{ name, before, after, stats string }{
		{"two lines", "first\nsecond\n", "second\nfirst\n", "1\t1\tREADME.md\n"},
		{"95-line sections", first.String() + second.String(), second.String() + first.String(), "95\t95\tREADME.md\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := prepareReadmeFix(t, []byte(tc.before), []byte(tc.after))
			patch := heldReadmePatch(t, []byte(tc.before), f.capture)
			stats := applyReadmeFix(t, f, patch)
			minimal := string(patchGit(t, f.root, nil, "diff", "--minimal", "--numstat", f.base, f.fix, "--", "README.md"))
			t.Logf("run_patch numstat %q; git diff --minimal %q; applied tree exact", stats, minimal)
			if stats != tc.stats || stats != minimal {
				t.Fatalf("moved content rewritten: got %q; want %q", stats, tc.stats)
			}
		})
	}
}
