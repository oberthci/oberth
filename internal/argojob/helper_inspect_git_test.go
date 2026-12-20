package argojob

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

func sourceInspectionRuntime(t *testing.T) (holdRuntime, *gittest.Fixture) {
	t.Helper()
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
	return r, repo
}

// The delivered index comes from read-tree without stat data, so the first
// diff refreshes it. That refresh is not a Git write the hold refuses.
func TestSourceInspectionDiffRefreshesDeliveredIndex(t *testing.T) {
	r, repo := sourceInspectionRuntime(t)
	repo.Write(t, "other.txt", []byte("untouched\n"))
	repo.CommitFile(t, "second")
	repo.Git(t, repo.Work, "read-tree", "HEAD")
	_, socket := startTestHoldOwner(t, r)
	repo.Write(t, "file.txt", []byte("repair\n"))
	for _, id := range []string{"diff-1", "diff-2"} {
		request := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: id, Op: "exec", Argv: []string{"git", "-C", repo.Work, "diff"}}
		_, next := sendHold(t, socket, request)
		if frame := finalHold(t, next); frame.Type != "exit" || frame.Code != 0 {
			t.Fatal("index refresh refused a read", id, frame)
		}
	}
}

func TestSourceInspectionRestoresGitBeforeReply(t *testing.T) {
	r, repo := sourceInspectionRuntime(t)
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

func TestTimedOutInspectionKillsItsCommand(t *testing.T) {
	runtime, repo := sourceInspectionRuntime(t)
	checkpoint, err := assistpatch.CheckpointGit(t.Context(), repo.Work)
	if err != nil {
		t.Fatal(err)
	}
	defer checkpoint.Close()
	child, ctx := inspectionWithoutOwnedGroup(t)
	child.git = checkpoint
	o := &holdOwner{runtime: runtime}
	frame := o.finishInspection(ctx, child, holdFrame{Type: "timeout"})
	if ctx.Err() != nil || frame.Type != "timeout" || o.gitRestoreFailed {
		t.Fatal("finish did not stop the command and restore Git before the watchdog", frame, ctx.Err())
	}
}

func inspectionWithoutOwnedGroup(t *testing.T) (*inspection, context.Context) {
	t.Helper()
	// Use a plain child process with no dedicated group as the signal target.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo ready; read line")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close() })
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(output).ReadString('\n')
	child := &inspection{cmd: cmd, done: make(chan struct{})}
	go func() { child.err = cmd.Wait(); close(child.done) }()
	t.Cleanup(func() {
		cancel()
		<-child.done
	})
	if err != nil || line != "ready\n" {
		t.Fatal("command did not start", line, err)
	}
	return child, ctx
}
