package argojob

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func indexGit(t *testing.T, root string, args ...string) []byte {
	t.Helper()
	// Finish automatic maintenance before a hold snapshots guarded Git metadata.
	// Detached maintenance can otherwise remove objects/maintenance.lock in hold.
	args = append([]string{"-c", "maintenance.autoDetach=false", "-c", "gc.autoDetach=false"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = root
	cmd.Env = controllertest.Environment("GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=1", "GIT_AUTHOR_NAME=index-test", "GIT_AUTHOR_EMAIL=index@example.com", "GIT_COMMITTER_NAME=index-test", "GIT_COMMITTER_EMAIL=index@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
	return out
}

func writeIndexFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func readIndexFile(t *testing.T, root string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, ".git/index"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func indexRepository(t *testing.T, format string) string {
	t.Helper()
	root := t.TempDir()
	indexGit(t, root, "init", "-b", "main", "--object-format="+format)
	writeIndexFile(t, filepath.Join(root, "a.txt"), []byte("before\n"))
	indexGit(t, root, "add", "a.txt")
	indexGit(t, root, "commit", "-m", "delivered")
	return root
}

func indexHoldOwner(t *testing.T, root string, fallback bool) *holdOwner {
	t.Helper()
	r, _ := testHoldRuntime(t)
	r.sourceRoot = root
	old := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return old(key)
	}
	if !fallback {
		manifest, err := assistpatch.Empty().Manifest("run", "commit", "native", "uid").Encode()
		if err != nil {
			t.Fatal(err)
		}
		writeIndexFile(t, filepath.Join(r.root, assistpatch.ManifestFile), manifest)
	}
	o, _ := startTestHoldOwner(t, r)
	if o.captureErr != nil || (o.manifestErr != nil) != fallback {
		t.Fatal("hold entry failed", o.captureErr, o.manifestErr)
	}
	return o
}

func captureIndexHold(t *testing.T, o *holdOwner) assistpatch.Capture {
	t.Helper()
	value, err := o.patchValue(t.Context(), "capture")
	if err != nil {
		t.Fatal("index changes refused capture", err)
	}
	return value.(assistpatch.Capture)
}

func admitIndexRerun(t *testing.T, o *holdOwner) {
	t.Helper()
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" || len(o.dispatch) != 1 {
		t.Fatal("index changes refused rerun", frame)
	}
}

func sealForgedIndex(data []byte, format string) []byte {
	if format == "sha256" {
		sum := sha256.Sum256(data[:len(data)-sha256.Size])
		copy(data[len(data)-sha256.Size:], sum[:])
	} else {
		sum := sha1.Sum(data[:len(data)-sha1.Size])
		copy(data[len(data)-sha1.Size:], sum[:])
	}
	return data
}

func TestAssistGitIndexStatForgeryRestored(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		for _, point := range []string{"capture", "rerun"} {
			t.Run(format+"/"+point, func(t *testing.T) { checkIndexStatForgery(t, format, point) })
		}
	}
}

func checkIndexStatForgery(t *testing.T, format, point string) {
	t.Helper()
	root := indexRepository(t, format)
	// Prepopulate the changed blob so staging in the hold only changes index.
	blob := filepath.Join(t.TempDir(), "blob")
	writeIndexFile(t, blob, []byte("after!\n"))
	indexGit(t, root, "hash-object", "-w", blob)
	delivered := readIndexFile(t, root)
	o := indexHoldOwner(t, root, false)
	file := filepath.Join(root, "a.txt")
	writeIndexFile(t, file, []byte("after!\n"))
	// Old mtime avoids Git's racy-clean fallback, exposing the stat forgery.
	if err := os.Chtimes(file, time.Unix(1000000000, 0), time.Unix(1000000000, 0)); err != nil {
		t.Fatal(err)
	}
	if point == "rerun" {
		captureIndexHold(t, o)
	}
	indexGit(t, root, "add", "a.txt")
	forged := bytes.Clone(delivered)
	// Copy Git's own lstat fields onto the old blob id and seal its checksum.
	copy(forged[12:52], readIndexFile(t, root)[12:52])
	sealForgedIndex(forged, format)
	writeIndexFile(t, filepath.Join(root, ".git/index"), forged)
	if status := indexGit(t, root, "status", "--porcelain", "--untracked-files=no"); len(status) != 0 {
		t.Fatalf("probe did not hide the change: %q", status)
	}
	if diff := indexGit(t, root, "diff", "--", "a.txt"); len(diff) != 0 {
		t.Fatalf("probe did not hide the diff: %q", diff)
	}
	swept := false
	o.runtime.quiesce = func(context.Context) error {
		// The last writer replaces index and leaves a lock during the sweep.
		writeIndexFile(t, filepath.Join(root, ".git/index"), forged)
		writeIndexFile(t, filepath.Join(root, ".git/index.lock"), []byte("stale"))
		swept = true
		return nil
	}
	if point == "capture" {
		capture := captureIndexHold(t, o)
		if string(capture.Changes["a.txt"].File.Data) != "after!\n" {
			t.Fatal("patch lost the real content", capture)
		}
	} else {
		admitIndexRerun(t, o)
	}
	if !swept || !bytes.Equal(readIndexFile(t, root), delivered) {
		t.Fatal("index was not restored after quiesce")
	}
	if status := string(indexGit(t, root, "status", "--porcelain", "--untracked-files=no")); status != " M a.txt\n" {
		t.Fatalf("Git did not rehash the restored index: %q", status)
	}
	if diff := indexGit(t, root, "diff", "--", "a.txt"); !bytes.Contains(diff, []byte("+after!")) {
		t.Fatalf("rerun diff missed the change: %q", diff)
	}
}

func TestAssistGitIndexForgedTreeRestored(t *testing.T) {
	for _, point := range []string{"capture", "rerun"} {
		t.Run(point, func(t *testing.T) {
			root := indexRepository(t, "sha1")
			wantTree := strings.TrimSpace(string(indexGit(t, root, "rev-parse", "HEAD^{tree}")))
			oldTree := strings.TrimSpace(string(indexGit(t, root, "mktree")))
			delivered := readIndexFile(t, root)
			pos := bytes.Index(delivered, []byte("TREE"))
			if pos < 0 {
				t.Fatal("Git did not create its TREE extension")
			}
			payload := append([]byte("\x001 0\n"), mustDecodeTree(t, oldTree)...)
			forged := append(bytes.Clone(delivered[:pos]), []byte("TREE")...)
			forged = binary.BigEndian.AppendUint32(forged, uint32(len(payload)))
			forged = append(forged, payload...)
			forged = sealForgedIndex(append(forged, make([]byte, sha1.Size)...), "sha1")
			o := indexHoldOwner(t, root, false)
			if point == "rerun" {
				captureIndexHold(t, o)
			}
			writeIndexFile(t, filepath.Join(root, ".git/index"), forged)
			if got := strings.TrimSpace(string(indexGit(t, root, "write-tree"))); got != oldTree {
				t.Fatal("Git did not honor the forged TREE", got)
			}
			if point == "capture" {
				captureIndexHold(t, o)
			} else {
				admitIndexRerun(t, o)
			}
			if !bytes.Equal(readIndexFile(t, root), delivered) {
				t.Fatal("forged TREE survived restore")
			}
			if got := strings.TrimSpace(string(indexGit(t, root, "write-tree"))); got != wantTree {
				t.Fatal("rerun retained the forged tree", got)
			}
		})
	}
}

func mustDecodeTree(t *testing.T, oid string) []byte {
	t.Helper()
	data, err := hex.DecodeString(oid)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAssistGitStatusRefreshRestored(t *testing.T) {
	for _, version := range []int{2, 3, 4} {
		for _, format := range []string{"sha1", "sha256"} {
			t.Run(fmt.Sprintf("v%d/%s", version, format), func(t *testing.T) {
				root := indexRepository(t, format)
				indexGit(t, root, "update-index", fmt.Sprintf("--index-version=%d", version))
				delivered := readIndexFile(t, root)
				o := indexHoldOwner(t, root, false)
				// Replace with identical content on a different inode, like source delivery.
				tmp := filepath.Join(root, "replacement")
				writeIndexFile(t, tmp, []byte("before\n"))
				if err := os.Rename(tmp, filepath.Join(root, "a.txt")); err != nil {
					t.Fatal(err)
				}
				indexGit(t, root, "status", "--porcelain")
				if bytes.Equal(readIndexFile(t, root), delivered) {
					t.Fatal("Git status did not refresh the raw index")
				}
				indexGit(t, root, "diff")
				if capture := captureIndexHold(t, o); len(capture.Changes) != 0 {
					t.Fatal("same-content rewrite changed source capture", capture)
				}
				if !bytes.Equal(readIndexFile(t, root), delivered) {
					t.Fatal("status refresh was not restored")
				}
			})
		}
	}
}

func TestAssistAbsentGitIndexRemoved(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, point := range []string{"capture", "rerun"} {
			t.Run(fmt.Sprintf("%s/fallback=%t", point, fallback), func(t *testing.T) {
				checkAbsentIndex(t, fallback, point)
			})
		}
	}
}

func checkAbsentIndex(t *testing.T, fallback bool, point string) {
	t.Helper()
	root := indexRepository(t, "sha1")
	if err := os.Remove(filepath.Join(root, ".git/index")); err != nil {
		t.Fatal(err)
	}
	o := indexHoldOwner(t, root, fallback)
	if point == "rerun" {
		captureIndexHold(t, o)
	}
	writeIndexFile(t, filepath.Join(root, ".git/index"), []byte("created in hold"))
	writeIndexFile(t, filepath.Join(root, ".git/index.lock"), nil)
	if point == "capture" {
		captureIndexHold(t, o)
	} else {
		admitIndexRerun(t, o)
	}
	for _, name := range []string{"index", "index.lock"} {
		if _, err := os.Lstat(filepath.Join(root, ".git", name)); !os.IsNotExist(err) {
			t.Fatal("created index or stale lock survived", name, err)
		}
	}
}

func TestAssistGitIndexSkipHashRestored(t *testing.T) {
	root := indexRepository(t, "sha1")
	indexGit(t, root, "config", "index.skipHash", "true")
	indexGit(t, root, "update-index", "--force-write-index")
	delivered := readIndexFile(t, root)
	if !bytes.Equal(delivered[len(delivered)-sha1.Size:], make([]byte, sha1.Size)) {
		t.Fatal("Git did not write a skipHash index")
	}
	o := indexHoldOwner(t, root, true)
	writeIndexFile(t, filepath.Join(root, ".git/index"), []byte("arbitrary held index"))
	captureIndexHold(t, o)
	if !bytes.Equal(readIndexFile(t, root), delivered) {
		t.Fatal("skipHash index was not restored verbatim")
	}
}

func TestAssistGitIndexEntryFailureCannotReusePreviousGeneration(t *testing.T) {
	root := indexRepository(t, "sha1")
	o := indexHoldOwner(t, root, false)
	config := filepath.Join(root, ".git/config")
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), config); err != nil {
		t.Fatal(err)
	}
	o.captureEntry(t.Context())
	writeIndexFile(t, filepath.Join(root, ".git/index"), []byte("next generation index"))
	if _, err := o.patchValue(t.Context(), "capture"); err == nil {
		t.Fatal("failed hold entry accepted capture")
	}
	if got := string(readIndexFile(t, root)); got != "next generation index" {
		t.Fatal("failed hold entry restored a previous generation's index", got)
	}
}
