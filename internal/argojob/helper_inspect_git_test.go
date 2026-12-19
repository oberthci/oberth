package argojob

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func TestSourceInspectionRestoresGitBeforeReply(t *testing.T) {
	r, _ := testHoldCommandRuntime(t)
	repo := gittest.New(t)
	r.sourceRoot = repo.Work
	env := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_SOURCE" {
			return "1"
		}
		return env(key)
	}
	gitPath := filepath.Join(repo.Work, ".git", "config")
	before, err := os.ReadFile(gitPath)
	if err != nil {
		t.Fatal(err)
	}
	r.start = func(argv []string, input string) (*inspection, error) {
		// Model an inspection that edits source and also changes Git metadata.
		repo.Write(t, "file.txt", []byte("repair from inspection\n"))
		if err := os.WriteFile(gitPath, []byte("[core]\n\tbare = true\n"), 0600); err != nil {
			return nil, err
		}
		return startInspection(argv, input)
	}
	o, socket := startTestHoldOwner(t, r)
	request := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "repair", Op: "exec", Argv: []string{"true"}}
	_, next := sendHold(t, socket, request)
	frame := finalHold(t, next)
	if frame.Type != "refused" || frame.Reason != "Git metadata changes were undone" || frame.Remedy != "Edit files here and commit outside the hold." {
		t.Fatal("inspection did not report the rollback", frame)
	}
	after, err := os.ReadFile(gitPath)
	if err != nil || string(after) != string(before) {
		t.Fatal("inspection left changed Git metadata", err)
	}
	patch, err := assistpatch.CollectSource(t.Context(), repo.Work, o.snapshot, assistpatch.SourcePolicy{})
	if err != nil || string(patch.Changes["file.txt"].File.Data) != "repair from inspection\n" {
		t.Fatal("inspection did not preserve the source repair", err, patch.Changes)
	}
}
