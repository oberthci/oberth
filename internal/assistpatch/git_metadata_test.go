package assistpatch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestAssistPatchRefusesGitMetadataChanges(t *testing.T) {
	for _, name := range []string{"config", "config.worktree", "hooks/pre-commit", "info/attributes", "objects/included-config", "index", "refs/heads/main"} {
		for _, change := range []string{"add", "edit", "delete", "exec"} {
			t.Run(name+"/"+change, func(t *testing.T) {
				checkGitMetadataChange(t, name, change)
			})
		}
	}
}

func checkGitMetadataChange(t *testing.T, name, change string) {
	t.Helper()
	root := t.TempDir()
	path := ".git/" + name
	if change != "add" {
		put(t, root, path, []byte("before\n"))
		if name == "index" {
			put(t, root, path, testGitIndex(indexFixture{version: 2}))
		}
	}
	before, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	switch change {
	case "add", "edit":
		put(t, root, path, []byte("[core]\nfsmonitor = unreviewed\n"))
	case "delete":
		err = os.Remove(filepath.Join(root, path))
	case "exec":
		err = os.Chmod(filepath.Join(root, path), 0755)
	}
	if err != nil {
		t.Fatal(err)
	}
	_, err = CollectSource(t.Context(), root, before, SourcePolicy{Excludes: []string{".git"}})
	if err == nil || publicerr.Classify(err).Reason() != "git metadata changed in hold" {
		t.Fatal("unreviewed git metadata accepted", err)
	}
}

func TestAssistPatchUnchangedGitMetadataIsPrivate(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/config", []byte("[core]\nbare = false\n"))
	before, err := SnapshotRoot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	put(t, root, "fix", []byte("reviewed\n"))
	capture := collectTest(t, root, before)
	if len(capture.Changes) != 1 || string(capture.Changes["fix"].File.Data) != "reviewed\n" {
		t.Fatal("git metadata leaked into patch", capture)
	}
}

func TestAssistPatchGitMetadataCannotRedirect(t *testing.T) {
	for _, kind := range []string{"gitfile", "gitdir-link", "config-link"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			path := filepath.Join(root, ".git")
			if kind == "gitfile" {
				put(t, root, ".git", []byte("gitdir: "+outside+"\n"))
			} else {
				if kind == "config-link" {
					if err := os.Mkdir(path, 0755); err != nil {
						t.Fatal(err)
					}
					path = filepath.Join(path, "config")
				}
				if err := os.Symlink(outside, path); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := SnapshotRoot(t.Context(), root); err == nil {
				t.Fatal("external git metadata accepted")
			}
		})
	}
}
