package argojob_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestRunPatchOneLineReadmeIsMinimalAndAppliesAtC(t *testing.T) {
	var readme strings.Builder
	for i := 1; i <= 190; i++ {
		fmt.Fprintf(&readme, "README line %03d: keep the original source bytes.\n", i)
	}
	before := []byte(readme.String())
	after := bytes.Replace(before, []byte("line 095: keep"), []byte("line 095: fix"), 1)
	f := prepareReadmeFix(t, before, after)
	patch := heldReadmePatch(t, before, f.capture)
	stats := applyReadmeFix(t, f, patch)
	if len(patch) >= 1024 || stats != "1\t1\tREADME.md\n" || strings.Count(patch, "\n@@ ") != 1 {
		t.Fatalf("one-line held edit rewrites the README: %d bytes; numstat %s", len(patch), stats)
	}
}

type readmeFixFixture struct {
	root, base, fix string
	tree            []byte
	capture         assistpatch.Capture
}

func prepareReadmeFix(t *testing.T, before, after []byte) readmeFixFixture {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "README.md")
	compositionOK(t, os.WriteFile(path, before, 0644))
	patchGit(t, root, nil, "init", "-q")
	patchGit(t, root, nil, "add", "README.md")
	patchGit(t, root, nil, "commit", "-qm", "C")
	base := strings.TrimSpace(string(patchGit(t, root, nil, "rev-parse", "HEAD")))
	snapshot, err := assistpatch.SnapshotRoot(t.Context(), root)
	compositionOK(t, err)
	compositionOK(t, os.WriteFile(path, after, 0644))
	capture, err := assistpatch.CollectSource(t.Context(), root, snapshot, assistpatch.SourcePolicy{})
	compositionOK(t, err)
	change := capture.Changes["README.md"]
	if len(capture.Changes) != 1 || change.Before != (assistpatch.File{Data: before}).Stamp() || !bytes.Equal(change.File.Data, after) || change.File.Exec {
		t.Fatal("capture normalized bytes or mode")
	}
	patchGit(t, root, nil, "add", "README.md")
	patchGit(t, root, nil, "commit", "-qm", "fix")
	fix := strings.TrimSpace(string(patchGit(t, root, nil, "rev-parse", "HEAD")))
	fixTree := patchGit(t, root, nil, "rev-parse", "HEAD^{tree}")
	patchGit(t, root, nil, "reset", "--hard", base)
	return readmeFixFixture{root: root, base: base, fix: fix, tree: fixTree, capture: capture}
}

func applyReadmeFix(t *testing.T, f readmeFixFixture, patch string) string {
	t.Helper()
	stats := patchGit(t, f.root, []byte(patch), "apply", "--numstat", "-")
	t.Logf("README patch: %d bytes; git apply --numstat: %s", len(patch), strings.TrimSpace(string(stats)))
	patchGit(t, f.root, []byte(patch), "apply", "--check", "--index", "-")
	patchGit(t, f.root, []byte(patch), "apply", "--index", "-")
	if got := patchGit(t, f.root, nil, "write-tree"); !bytes.Equal(got, f.tree) {
		t.Fatal("patch applied to C differs from the fix commit")
	}
	return string(stats)
}

func heldReadmePatch(t *testing.T, before []byte, capture assistpatch.Capture) string {
	t.Helper()
	f, _ := patchNative(t)
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	compositionOK(t, tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0644, Size: int64(len(before))}))
	_, err := tw.Write(before)
	compositionOK(t, err)
	compositionOK(t, tw.Close())
	compositionOK(t, gz.Close())
	f.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), map[string]int64{"README.md": 0100644}, nil
	}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "preview" {
			return transport(ctx, q)
		}
		if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
			return err
		}
		_, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "exit", "generation": 1, "operation_id": id})
	}
	page, err := newTestExecutor(t, f.config).RunPatch(t.Context(), f.request.Binding, assistpatch.ReadRequest{})
	compositionOK(t, err)
	if page.Next != nil || len(page.Metadata.Files) != 1 || page.Metadata.Files[0] != "README.md" || f.writes != 0 || f.dispatches != 0 {
		t.Fatal("patch preview changed the hold or lost metadata", page.Metadata)
	}
	return page.Patch
}

func patchGit(t *testing.T, root string, input []byte, args ...string) []byte {
	t.Helper()
	args = append([]string{"-c", "user.name=Patch Test", "-c", "user.email=patch@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.autocrlf=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir, cmd.Stdin = root, bytes.NewReader(input)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return output
}
