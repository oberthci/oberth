//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRealCompositionPromotionFailureBeforeRecord(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.freshDataDirectory(t)
	f.git.Write(t, ".oberth/promotion.yaml", []byte("uplinks_may_promote: true\n"))
	f.prepareCommit(t)
	f.git.Write(t, "change.txt", []byte("tested source\n"))
	f.git.CommitFileAt(t, "branch change", "2000-01-02T00:00:00Z")
	f.prepareAdministrator(t)
	setHelperImage(t, f, "oberth.ci/oberth@sha256:"+strings.Repeat("b", 64))
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	if output, err := f.pushResult(t, "refs/heads/topic", "-o", "oberth.run=1"); err != nil {
		t.Fatal(err, output)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	f.deliverSource(t, run)
	f.finishNative(t, run)
	final := f.waitRun(t, func(r stateport.Run) bool { return r.Status == stepmodel.RunPassed })
	// The topic publication fences the repository's head evidence; settle it
	// so the promote fails at update-ref rather than at a superseded policy read.
	f.waitPublication(t, "publication:"+final.ID)
	checkPreRecordPromotionFailure(t, f, final)
	f.checkOnce(t)
}

func checkPreRecordPromotionFailure(t *testing.T, f *composedFixture, run stateport.Run) {
	t.Helper()
	restore := blockPromotionRefWrites(t, f)
	defer restore()
	command := newRepoAddCommand(t, f)
	if code := command.app.run(t.Context(), []string{"promote", *run.CommitSHA, "--repo", run.Repo}); code == 0 {
		t.Fatal("broken cache allowed promotion")
	}
	for _, want := range []string{"Server Git update-ref failed; no promotion recorded.", "Safe to call promote again", run.Repo, *run.CommitSHA} {
		if !strings.Contains(command.diagnostic.String(), want) {
			t.Fatal("CLI lost pre-record diagnosis", want, command.diagnostic.String())
		}
	}
	checkPreRecordPromotionLog(t, f, run)
	command.diagnostic.Reset()
	if code := command.app.run(t.Context(), []string{"promote", "status", *run.CommitSHA}); code == 0 || !strings.Contains(command.diagnostic.String(), "No promotion was recorded for this ID.") {
		t.Fatal("status hid failed preparation", code, command.diagnostic.String())
	}
	rows, err := f.owners.c.store.Promotions(t.Context(), stateport.RecordFilter{Repositories: []string{run.Repo}, SourceSHA: *run.CommitSHA, Limit: 50})
	if err != nil || len(rows) != 0 {
		t.Fatal("failed preparation recorded a promotion", rows, err)
	}
}

func blockPromotionRefWrites(t *testing.T, f *composedFixture) func() {
	t.Helper()
	keep := filepath.Join(filepath.Dir(f.config.DatabaseFile), "git", "origin", "team", "widget.git", "refs", "oberth", "keep")
	saved := keep + ".saved"
	if err := os.Rename(keep, saved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(saved); err == nil {
			_ = os.Remove(keep)
			_ = os.Rename(saved, keep)
		}
	})
	if err := os.WriteFile(keep, []byte("blocked namespace\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Remove(keep); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(saved, keep); err != nil {
			t.Fatal(err)
		}
	}
}

func checkPreRecordPromotionLog(t *testing.T, f *composedFixture, run stateport.Run) {
	t.Helper()
	count := 0
	for line := range strings.SplitSeq(f.trace.String(), "\n") {
		if !strings.HasPrefix(line, "promote repo=") {
			continue
		}
		count++
		for _, want := range []string{run.Repo, *run.CommitSHA, `operation="update-ref"`, "side=server", "before record", "non-directory in the way"} {
			if !strings.Contains(line, want) {
				t.Fatal("server log lost Git failure", want, line)
			}
		}
	}
	if count != 1 {
		t.Fatal("pre-record failure log count", count, f.trace.String())
	}
}
