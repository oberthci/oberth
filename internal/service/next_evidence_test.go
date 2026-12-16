package service_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
)

func TestNextResumedPassStartsEvidenceOnUnchangedGitRef(t *testing.T) {
	fix := unchangedGitFix(t)
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	nextSnapshot(&r)
	r.CommitSHA = &fix
	r.ObjectSHA = fix
	r.Origin.ResumedFrom = resumedID
	f.store.native.SeedRun(r)
	f.git.Resolve = func(context.Context, string, string) (gitport.Ref, error) {
		return gitport.Ref{Name: r.Ref, ObjectSHA: fix, CommitSHA: fix}, nil
	}
	calls := 0
	f.starter.Start = func(_ context.Context, q service.StartRequest) (apicontract.Receipt, error) {
		calls++
		if q.RerunOf != r.ID || q.Request.CommitSHA == nil || *q.Request.CommitSHA != fix || q.Request.Assist == nil || *q.Request.Assist {
			t.Fatal("wrong full-run source", q)
		}
		return apicontract.Receipt{ID: "full-evidence"}, nil
	}
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	want := "oberth run rerun " + r.ID
	if nextTestText(got.Next) != want {
		t.Fatalf("unchanged Git ref needs explicit evidence request: next=%q want=%q", nextTestText(got.Next), want)
	}
	call, err := f.s.PrepareRunRerun(t.Context(), workerCaller(), apicontract.RunRerunArgs{ID: r.ID})
	out, err := execute(t.Context(), call, err)
	if err != nil || out.ID != "full-evidence" || calls != 1 {
		t.Fatal("advised request did not start evidence", out, err, calls)
	}
}

// A real parked fix is already at the receive ref. An identical push cannot
// invoke its positively controlled pre-receive hook, even with a run option.
func unchangedGitFix(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	work := filepath.Join(root, "work")
	remote := filepath.Join(root, "remote.git")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git fixture: %s: %v", out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--bare", remote)
	git("-C", remote, "config", "receive.advertisePushOptions", "true")
	git("-C", remote, "config", "core.hooksPath", filepath.Join(remote, "hooks"))
	git("init", "--initial-branch=topic", work)
	git("-C", work, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "fixed")
	git("-C", work, "remote", "add", "oberth", remote)
	// Git still writes the option of an unchanged push after receive-pack may
	// have ended; reading to the end keeps that write from breaking the pipe.
	git("-C", work, "config", "remote.oberth.receivepack", `sh -c 'git receive-pack "$@"; status=$?; cat >/dev/null; exit $status' receive-pack`)
	hook := filepath.Join(remote, "hooks", "pre-receive")
	marker := filepath.Join(remote, "received")
	if err := testwait.WriteExecutable(hook, []byte("#!/bin/sh\ncat > received\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git("-C", work, "push", "-u", "oberth", "HEAD")
	if err := os.Remove(marker); err != nil {
		t.Fatal("positive receive control failed", err)
	}
	git("-C", work, "push", "oberth", "HEAD", "-o", "oberth.run=1")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unchanged push unexpectedly invoked receive", err)
	}
	return git("-C", work, "rev-parse", "HEAD")
}
