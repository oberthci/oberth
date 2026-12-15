package assistpatch

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func gitBinaryPatch(t *testing.T, name string, before, after File) []byte {
	t.Helper()
	root := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", root}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v: %s", args[0], err, out)
		}
		return out
	}
	run("init", "--quiet")
	if !before.Deleted {
		put(t, root, name, before.Data)
		run("add", "--", name)
	}
	if after.Deleted {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	} else {
		put(t, root, name, after.Data)
		if after.Exec {
			if err := os.Chmod(filepath.Join(root, name), 0755); err != nil {
				t.Fatal(err)
			}
		}
		if before.Deleted {
			run("add", "--intent-to-add", "--", name)
		}
	}
	return run("diff", "--binary", "--full-index", "--no-ext-diff", "--", name)
}

func TestBinaryPatchRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after File
	}{
		{"add", File{Deleted: true}, File{Data: []byte{0, 255, 1}}},
		{"replace", File{Data: []byte{0, 255, 1}}, File{Data: []byte{0, 254, 2}}},
		{"delete", File{Data: []byte{0, 255, 1}}, File{Deleted: true}},
		{"to text", File{Data: []byte{0, 255, 1}}, File{Data: []byte("text\n")}},
		{"from text", File{Data: []byte("text\n")}, File{Data: []byte{0, 255, 1}}},
		{"mode", File{Data: []byte{0, 255, 1}}, File{Data: []byte{0, 255, 1}, Exec: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "nested/file with spaces.gz"
			base, overlay := map[string]File{name: tc.before}, map[string]File{name: tc.after}
			checkBinaryRoundTrip(t, name, base, overlay)
		})
	}
}

func TestBinarySubmissionFileBound(t *testing.T) {
	for _, size := range []int{MaxFile, MaxFile + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			patch := gitBinaryPatch(t, "fixture.gz", File{Deleted: true}, File{Data: make([]byte, size)})
			s, err := ParseSubmission(t.Context(), string(patch))
			if size == MaxFile {
				if err == nil {
					_, err = s.Capture(t.Context(), nil, nil)
				}
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			p := publicerr.Classify(err)
			want := fmt.Sprintf("\"fixture.gz\": %d bytes; limit %d bytes.", size, MaxFile)
			if err == nil || p.Reason() != FileBoundsReason || p.Detail != want || strings.ContainsAny(p.Detail, "\r\n") {
				t.Fatal("file refusal changed", err)
			}
		})
	}
}

func TestBinaryGitDeltaSubmission(t *testing.T) {
	before := bytes.Repeat([]byte("\x00fixture data\n"), 5000)
	after := bytes.Clone(before)
	copy(after[3000:], "changed")
	patch := gitBinaryPatch(t, "fixture.gz", File{Data: before}, File{Data: after})
	if !bytes.Contains(patch, []byte("\ndelta ")) {
		t.Fatal("git did not produce delta")
	}
	s, err := ParseSubmission(t.Context(), string(patch))
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Capture(t.Context(), map[string]File{"fixture.gz": {Data: before}}, nil)
	if err != nil || !bytes.Equal(c.Changes["fixture.gz"].File.Data, after) {
		t.Fatal("delta changed", err)
	}
}

func checkBinaryRoundTrip(t *testing.T, name string, base, overlay map[string]File) {
	t.Helper()
	for _, producer := range []string{"export", "git"} {
		t.Run(producer, func(t *testing.T) {
			var patch []byte
			var err error
			if producer == "export" {
				patch, err = Diff(base, overlay)
			} else {
				patch = gitBinaryPatch(t, name, base[name], overlay[name])
			}
			if err != nil {
				t.Fatal(err)
			}
			checkBinarySubmission(t, patch, base, overlay)
		})
	}
}

func TestBinaryGitDeltaFileBound(t *testing.T) {
	patch := gitBinaryPatch(t, "fixture.gz", File{Data: make([]byte, MaxFile)}, File{Data: make([]byte, MaxFile+1)})
	if !bytes.Contains(patch, []byte("\ndelta ")) {
		t.Fatal("git did not produce delta")
	}
	_, err := ParseSubmission(t.Context(), string(patch))
	p := publicerr.Classify(err)
	want := fmt.Sprintf("\"fixture.gz\": %d bytes; limit %d bytes.", MaxFile+1, MaxFile)
	if err == nil || p.Reason() != FileBoundsReason || p.Detail != want {
		t.Fatal("expanded delta bound changed", err)
	}
}

func TestBinarySubmissionRefusedPaths(t *testing.T) {
	patch := gitBinaryPatch(t, "fixture.gz", File{Deleted: true}, File{Data: []byte{0, 255}})
	for _, tc := range []struct{ path, reason string }{
		{".git/config", "patch path outside source"},
		{"../outside", "patch path outside source"},
		{".oberth/build.yaml", "patch includes .oberth files"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			_, err := ParseSubmission(t.Context(), strings.ReplaceAll(string(patch), "fixture.gz", tc.path))
			if err == nil || publicerr.Classify(err).Reason() != tc.reason {
				t.Fatal("binary path refusal changed", err)
			}
		})
	}
}

func TestBinaryPatchMixedFiles(t *testing.T) {
	overlay := map[string]File{"first": {Data: []byte{255}}, "middle": {Data: []byte("text\n")}, "last": {Data: []byte{0, 255}}}
	patch, err := Diff(nil, overlay)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseSubmission(t.Context(), string(patch))
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Capture(t.Context(), nil, nil)
	if err != nil || len(c.Changes) != len(overlay) {
		t.Fatal("mixed patch changed", err)
	}
	for p, f := range overlay {
		if c.Changes[p].File.Stamp() != f.Stamp() {
			t.Fatal("mixed patch bytes changed", p)
		}
	}
}

func checkBinarySubmission(t *testing.T, patch []byte, base, overlay map[string]File) {
	t.Helper()
	submission, err := ParseSubmission(t.Context(), string(patch))
	if err != nil {
		t.Fatal(err)
	}
	c, err := submission.Capture(t.Context(), base, nil)
	if err != nil || len(c.Changes) != len(overlay) {
		t.Fatal("binary submission changed", err)
	}
	root := t.TempDir()
	for p, f := range base {
		if !f.Deleted {
			put(t, root, p, f.Data)
		}
	}
	handle := submittedTestRoot(t, root)
	if _, err := ApplySubmitted(t.Context(), handle, c); err != nil {
		t.Fatal(err)
	}
	if err := CheckSubmitted(t.Context(), handle, c); err != nil {
		t.Fatal(err)
	}
	checkPatchedFiles(t, root, overlay)
}
