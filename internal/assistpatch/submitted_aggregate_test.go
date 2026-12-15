package assistpatch

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestBinarySubmissionAggregateBeforeGit(t *testing.T) {
	for _, kind := range []string{"literal replacement", "literal original", "delta replacement", "delta original", "mixed binary", "mixed"} {
		t.Run(kind, func(t *testing.T) {
			patch := aggregateSubmissionPatch(t, kind)
			marker := forbidSubmissionGit(t)
			_, err := ParseSubmission(t.Context(), string(patch))
			if err == nil || publicerr.Classify(err).Reason() != TotalBoundsReason {
				t.Fatal("decoded aggregate accepted", err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("Git ran before aggregate refusal", err)
			}
		})
	}
}

func aggregateSubmissionPatch(t *testing.T, kind string) []byte {
	t.Helper()
	var patch []byte
	for _, name := range []string{"a", "b"} {
		before, after := aggregateSubmissionFiles(kind, name)
		part := gitBinaryPatch(t, name, before, after)
		if strings.HasPrefix(kind, "delta") && !bytes.Contains(part, []byte("\ndelta ")) {
			t.Fatal("fixture lacks Git delta")
		}
		patch = append(patch, part...)
	}
	return patch
}

func aggregateSubmissionFiles(kind, name string) (File, File) {
	before := File{Deleted: true}
	after := File{Data: make([]byte, 4<<20)}
	switch kind {
	case "literal original":
		before, after = after, before
	case "delta replacement":
		before = File{Data: make([]byte, 3<<20)}
	case "delta original":
		before, after = after, File{Data: make([]byte, 3<<20)}
	case "mixed binary":
		if name == "a" {
			before = File{Data: make([]byte, 3<<20)}
		}
	case "mixed":
		if name == "b" {
			after.Data = append(bytes.Repeat([]byte("x"), 3<<20), '\n')
		} else {
			after.Data = make([]byte, MaxFile)
		}
	}
	return before, after
}

func TestMixedSubmissionCaptureBoundBeforeGit(t *testing.T) {
	binary, err := Diff(nil, map[string]File{"b": {Data: make([]byte, 4<<20)}})
	if err != nil {
		t.Fatal(err)
	}
	patch := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-x\n+y\n" + string(binary)
	s, err := ParseSubmission(t.Context(), patch)
	if err != nil {
		t.Fatal(err)
	}
	marker := forbidSubmissionGit(t)
	base := map[string]File{"a": {Data: []byte("x\n" + strings.Repeat("tail\n", (4<<20)/5))}}
	c, err := s.Capture(t.Context(), base, nil)
	if err == nil || publicerr.Classify(err).Reason() != TotalBoundsReason || len(c.Changes) != 0 {
		t.Fatal("mixed aggregate checked after retaining bodies", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("Git applied before aggregate refusal", err)
	}
}

func TestBinarySubmissionSeparateAggregateBudgets(t *testing.T) {
	base := map[string]File{"a": {Data: make([]byte, 4<<20)}, "b": {Data: make([]byte, 3<<20)}}
	after := map[string]File{"a": {Data: make([]byte, 3<<20)}, "b": {Data: make([]byte, 4<<20)}}
	patch, err := Diff(base, after)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSubmission(t.Context(), string(patch))
	if err != nil {
		t.Fatal("separate budgets combined", err)
	}
	c, err := s.Capture(t.Context(), base, nil)
	if err != nil || len(c.Changes) != 2 {
		t.Fatal("at-limit submission refused", err)
	}
}

func forbidSubmissionGit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "called")
	script := fmt.Sprintf("#!/bin/sh\n: > '%s'\nexit 1\n", marker)
	if err := testwait.WriteExecutable(filepath.Join(dir, "git"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return marker
}

func TestMixedTraditionalSubmissionBoundBeforeGit(t *testing.T) {
	binary, err := Diff(nil, map[string]File{"b": {Data: make([]byte, MaxFile)}})
	if err != nil {
		t.Fatal(err)
	}
	text := "--- /dev/null\n+++ b/a\n@@ -0,0 +1 @@\n+" + strings.Repeat("x", 3<<20) + "\n"
	for _, patch := range []string{text + string(binary), string(binary) + text} {
		t.Run(fmt.Sprint(len(patch), strings.HasPrefix(patch, "diff")), func(t *testing.T) {
			marker := forbidSubmissionGit(t)
			_, err := ParseSubmission(t.Context(), patch)
			if err == nil || publicerr.Classify(err).Reason() != TotalBoundsReason {
				t.Fatal("traditional text omitted from aggregate", err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("Git ran before mixed aggregate refusal", err)
			}
		})
	}

}

func TestSubmissionWithoutGitHeader(t *testing.T) {
	patch := "--- a/a\n+++ b/a\n@@ -1 +1 @@\n-before\n\\ No newline at end of file\n+after text\n\\ No newline at end of file\n"
	s, err := ParseSubmission(t.Context(), patch)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Capture(t.Context(), map[string]File{"a": {Data: []byte("before")}}, nil)
	if err != nil || string(c.Changes["a"].File.Data) != "after text" {
		t.Fatal("traditional text patch changed", err)
	}
}

func TestRepeatedSubmissionCaptureBoundBeforeGit(t *testing.T) {
	binary, err := Diff(nil, map[string]File{"b": {Data: make([]byte, (4<<20)-3)}})
	if err != nil {
		t.Fatal(err)
	}
	insert := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -0,0 +1 @@\n+x\n"
	s, err := ParseSubmission(t.Context(), insert+insert+string(binary))
	if err != nil {
		t.Fatal(err)
	}
	marker := forbidSubmissionGit(t)
	base := map[string]File{"a": {Data: bytes.Repeat([]byte("x\n"), 3<<19)}}
	c, err := s.Capture(t.Context(), base, nil)
	if err == nil || publicerr.Classify(err).Reason() != TotalBoundsReason || len(c.Changes) != 0 {
		t.Fatal("repeated text changes omitted from aggregate", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("Git applied before repeated-path aggregate refusal", err)
	}
}

func TestRepeatedSubmissionPaths(t *testing.T) {
	first := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-first\n+second value\n"
	second := "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-second value\n+third\n"
	s, err := ParseSubmission(t.Context(), first+second)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Capture(t.Context(), map[string]File{"a": {Data: []byte("first\n")}}, nil)
	if err != nil || string(c.Changes["a"].File.Data) != "third\n" {
		t.Fatal("sequential patch changed", err)
	}
}

func TestRepeatedBinarySubmissionAggregate(t *testing.T) {
	const recordSize = 512 << 10
	for _, direction := range []string{"replacement", "preimage"} {
		t.Run(direction, func(t *testing.T) {
			var records []submissionSize
			for i := 0; i < MaxBytes/recordSize; i++ {
				size := submissionSize{after: recordSize, decodedAfter: recordSize, binary: true}
				if direction == "preimage" {
					size.before, size.after = size.after, 0
					size.decodedBefore, size.decodedAfter = size.decodedAfter, 0
				}
				records = append(records, size)
			}
			// These are decoded record sizes, without allocating their bodies.
			sizes := map[string][]submissionSize{"fixture.gz": records}
			if err := checkSubmittedSizes(sizes); err != nil {
				t.Fatal("at-limit repeated records refused", err)
			}
			sizes["fixture.gz"] = append(records, records[0])
			err := checkSubmittedSizes(sizes)
			p := publicerr.Classify(err)
			want := fmt.Sprintf("After %q: total %d bytes; limit %d bytes.", "fixture.gz", MaxBytes+recordSize, MaxBytes)
			if err == nil || p.Reason() != TotalBoundsReason || p.Detail != want {
				t.Fatal("repeated binary records omitted from aggregate", err)
			}
		})
	}
}
