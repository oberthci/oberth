package assistpatch

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func TestDiffLocalizedHunksApplyExactly(t *testing.T) {
	var source strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&source, "line %02d\n", i)
	}
	base := source.String()
	for _, tc := range []struct {
		name, before, after   string
		hunks, added, removed int
	}{
		{"unchanged", base, base, 0, 0, 0},
		{"middle", base, strings.Replace(base, "line 15", "fixed 15", 1), 1, 1, 1},
		{"first", base, strings.Replace(base, "line 01", "fixed 01", 1), 1, 1, 1},
		{"last", base, strings.Replace(base, "line 30", "fixed 30", 1), 1, 1, 1},
		{"separate", base, strings.NewReplacer("line 05", "fixed 05", "line 25", "fixed 25").Replace(base), 2, 2, 2},
		{"merged context", base, strings.NewReplacer("line 05", "fixed 05", "line 11", "fixed 11").Replace(base), 1, 2, 2},
		{"adjacent", base, strings.NewReplacer("line 05", "fixed 05", "line 06", "fixed 06").Replace(base), 1, 2, 2},
		{"insert start", base, "new\n" + base, 1, 1, 0},
		{"insert end", base, base + "new\n", 1, 1, 0},
		{"delete start", base, strings.TrimPrefix(base, "line 01\n"), 1, 0, 1},
		{"delete end", base, strings.TrimSuffix(base, "line 30\n"), 1, 0, 1},
		{"offset hunks", base, "new\n" + strings.Replace(base, "line 25\n", "", 1), 2, 1, 1},
		{"empty before", "", "new\n", 1, 1, 0},
		{"empty after", "old\n", "", 1, 0, 1},
		{"no final newline", "a\nb\nc", "a\nB\nc", 1, 1, 1},
		{"remove final newline", "a\nb\n", "a\nb", 1, 1, 1},
		{"add final newline", "a\nb", "a\nb\n", 1, 1, 1},
		{"CRLF", "a\r\nb\r\nc\r\n", "a\r\nB\r\nc\r\n", 1, 1, 1},
		{"CRLF to LF", "a\r\nb\r\n", "a\nb\n", 1, 2, 2},
		{"blank lines", "\n\n\n\n\n\n\n", "\n\n\nfixed\n\n\n\n", 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[string]File{"f": {Data: []byte(tc.before)}}
			after := map[string]File{"f": {Data: []byte(tc.after)}}
			patch, err := Diff(before, after)
			if err != nil {
				t.Fatal(err)
			}
			assertDiffShape(t, patch, diffShape{tc.hunks, tc.added, tc.removed})
			if len(patch) == 0 {
				return
			}
			applyExactDiff(t, before, after, patch)
		})
	}
}

func TestDiffLargeReplacementKeepsUnchangedEnds(t *testing.T) {
	before := strings.Repeat("prefix\n", 300) + strings.Repeat("old\n", 300) + strings.Repeat("suffix\n", 300)
	after := strings.ReplaceAll(before, "old\n", "new\n")
	a := map[string]File{"f": {Data: []byte(before)}}
	b := map[string]File{"f": {Data: []byte(after)}}
	patch, err := Diff(a, b)
	if err != nil {
		t.Fatal(err)
	}
	assertDiffShape(t, patch, diffShape{1, 300, 300})
	applyExactDiff(t, a, b, patch)
}

func TestDiffThreeLinesOfContext(t *testing.T) {
	before := "outside\na\nb\nc\nold\nd\ne\nf\noutside\n"
	after := strings.Replace(before, "old", "new", 1)
	patch, err := Diff(map[string]File{"f": {Data: []byte(before)}}, map[string]File{"f": {Data: []byte(after)}})
	if err != nil {
		t.Fatal(err)
	}
	want := "diff --git a/f b/f\n--- a/f\n+++ b/f\n@@ -2,7 +2,7 @@\n a\n b\n c\n-old\n+new\n d\n e\n f\n"
	if string(patch) != want {
		t.Fatalf("got\n%s\nwant\n%s", patch, want)
	}
}

type diffShape struct{ hunks, added, removed int }

func assertDiffShape(t *testing.T, patch []byte, want diffShape) {
	t.Helper()
	var gotHunks, gotAdded, gotRemoved int
	for _, line := range strings.Split(string(patch), "\n") {
		switch {
		case strings.HasPrefix(line, "@@ "):
			gotHunks++
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			gotAdded++
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			gotRemoved++
		}
	}
	if gotHunks != want.hunks || gotAdded != want.added || gotRemoved != want.removed {
		t.Fatalf("got %d hunks, -%d/+%d; want %d hunks, -%d/+%d\n%s", gotHunks, gotRemoved, gotAdded, want.hunks, want.removed, want.added, patch)
	}
}

func applyExactDiff(t *testing.T, before, after map[string]File, patch []byte) {
	t.Helper()
	root := t.TempDir()
	for p, f := range before {
		put(t, root, p, f.Data)
	}
	cmd := exec.CommandContext(t.Context(), "git", "apply", "-")
	cmd.Dir, cmd.Stdin = root, bytes.NewReader(patch)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s\n%s", err, output, patch)
	}
	checkPatchedFiles(t, root, after)
}
