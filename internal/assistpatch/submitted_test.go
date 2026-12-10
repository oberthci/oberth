package assistpatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sourceFix = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-C a\n+fixed\n"

func TestSubmittedPatchUsesTrustedSource(t *testing.T) {
	s, err := ParseSubmission(t.Context(), sourceFix)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Capture(t.Context(), map[string]File{"a": {Data: []byte("C a\n")}}, nil)
	if err != nil || string(c.Changes["a"].File.Data) != "fixed\n" {
		t.Fatal(c, err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("C a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ApplySubmitted(t.Context(), root, c); err != nil {
		t.Fatal(err)
	}
	if err := CheckSubmitted(t.Context(), root, c); err != nil {
		t.Fatal(err)
	}
	// An already applied submission is safe to repeat after a lost reply.
	if err := ApplySubmitted(t.Context(), root, c); err != nil {
		t.Fatal(err)
	}
}

func TestSubmittedPatchRefusesUnsafeDiffs(t *testing.T) {
	for _, patch := range []string{
		strings.ReplaceAll(sourceFix, "a/a", "a/../../cache"),
		strings.ReplaceAll(sourceFix, "b/a", "b/../../cache"),
		strings.ReplaceAll(sourceFix, "a/a", "a//cache"),
		strings.ReplaceAll(strings.ReplaceAll(sourceFix, "a/a", "a/.git/config"), "b/a", "b/.git/config"),
		strings.ReplaceAll(strings.ReplaceAll(sourceFix, "a/a", "a/.oberth/build.yaml"), "b/a", "b/.oberth/build.yaml"),
		"diff --git a/a b/a\nold mode 100644\nnew mode 120000\n",
		"diff --git a/a b/a\nGIT binary patch\nliteral 0\nHcmV?d00001\n",
		"diff --git a/a b/b\nsimilarity index 100%\nrename from a\nrename to b\n",
		strings.Repeat("x", MaxBytes+1),
	} {
		_, err := ParseSubmission(t.Context(), patch)
		if err == nil {
			t.Fatalf("unsafe patch accepted: %.100q", patch)
		}
	}
}

func TestSubmittedPatchCannotReadOrWriteLinks(t *testing.T) {
	for _, shape := range []string{"leaf symlink", "parent symlink", "hardlink", "mismatch"} {
		t.Run(shape, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			sentinel := filepath.Join(outside, "private")
			if err := os.WriteFile(sentinel, []byte("private cache contents\n"), 0600); err != nil {
				t.Fatal(err)
			}
			p := makeSubmittedLink(t, shape, root, sentinel)

			before := File{Data: []byte("C a\n")}.Stamp()
			if shape == "hardlink" {
				before = File{Data: []byte("private cache contents\n")}.Stamp()
			}
			c := Capture{Changes: map[string]Change{p: {Before: before, File: File{Data: []byte("fixed\n")}}}}
			err := ApplySubmitted(t.Context(), root, c)
			if shape == "hardlink" && err != nil || shape != "hardlink" && err == nil {
				t.Fatal(shape, err)
			}
			b, err := os.ReadFile(sentinel)
			if err != nil || string(b) != "private cache contents\n" {
				t.Fatal("outside content changed", err)
			}
		})
	}
}

func TestSubmittedPatchBoundsAndCancellation(t *testing.T) {
	s, err := ParseSubmission(t.Context(), sourceFix)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Capture(ctx, map[string]File{"a": {Data: []byte("C a\n")}}, nil); err == nil {
		t.Fatal("canceled patch applied")
	}
	if _, err := s.Capture(t.Context(), map[string]File{"a": {Data: []byte("\x00")}}, nil); err == nil {
		t.Fatal("binary base accepted")
	}
}

func makeSubmittedLink(t *testing.T, shape, root, sentinel string) string {
	t.Helper()
	p := "a"
	var err error
	switch shape {
	case "leaf symlink":
		err = os.Symlink(sentinel, filepath.Join(root, p))
	case "parent symlink":
		p = "link/private"
		err = os.Symlink(filepath.Dir(sentinel), filepath.Join(root, "link"))
	case "hardlink":
		err = os.Link(sentinel, filepath.Join(root, p))
	case "mismatch":
		err = os.WriteFile(filepath.Join(root, p), []byte("private cache contents\n"), 0600)
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSubmittedPatchRoundTripsFileChanges(t *testing.T) {
	for _, name := range []string{"a", "file with spaces", "nested/a", "unicode-界"} {
		base := map[string]File{name: {Data: []byte("-- header-like source\n+++ new source\n")}}
		overlay := map[string]File{name: {Data: []byte("++ changed header-like source\n"), Exec: true}, "added": {Data: []byte("new file\n")}}
		patch, err := Diff(base, overlay)
		if err != nil {
			t.Fatal(err)
		}
		submission, err := ParseSubmission(t.Context(), string(patch))
		if err != nil {
			t.Fatal(name, err)
		}
		c, err := submission.Capture(t.Context(), base, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		for p, f := range overlay {
			if c.Changes[p].File.Stamp() != f.Stamp() {
				t.Fatal("source roundtrip changed", p)
			}
		}
	}
	base := map[string]File{"a": {Data: []byte("delete me\n")}}
	patch, err := Diff(base, map[string]File{"a": {Deleted: true}})
	if err != nil {
		t.Fatal(err)
	}
	submission, err := ParseSubmission(t.Context(), string(patch))
	if err != nil {
		t.Fatal(err)
	}
	c, err := submission.Capture(t.Context(), base, nil)
	if err != nil || !c.Changes["a"].File.Deleted {
		t.Fatal(c, err)
	}
}
