//go:build linux

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/containerimage"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/schedule"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestComposedScheduleSelectsFileOnItsBranch(t *testing.T) {
	t.Parallel()
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	f.git.Write(t, schedule.FileName, []byte(`schedules:
  - {name: nightly, cron: '0 3 * * *', branch: jobs, file: .oberth/demo.yaml}
  - {name: publish, cron: '0 4 * * *', file: .oberth/release.yaml}
`))
	f.git.CommitFile(t, "schedule the demo on jobs")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/main")
	// Only the scheduled branch contains the requested workflow.
	doc := strings.ReplaceAll(starterWorkflow(), containerimage.Utility, "oberth.ci/demo:1")
	f.git.Write(t, ".oberth/demo.yaml", []byte(doc))
	commit := f.git.CommitFile(t, "add demo workflow")
	f.git.Git(t, f.git.Work, "push", f.git.Bare, "HEAD:refs/heads/jobs")
	f.scheduleAccount(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	if f.scheduleAdmitted(t, "publish") || f.scheduleReason(t, "publish") == "" {
		t.Fatal("missing release schedule refusal")
	}
	parent := f.scheduledParent(t, commit)
	child := f.fireScheduledChild(t, parent, "803")
	native := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID == child.Name })
	f.assertDemoFile(t, native, commit)
	app, _, diag := f.revokeApplication(t)
	args := []string{"schedule", "trigger", "--repo", gittest.Repository, "--entry", "nightly", "--reason", "exercise the demo"}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	triggered := f.waitMatchingRun(t, func(r stateport.Run) bool { return r.ID != child.Name && r.Origin.ScheduleEntry == "nightly" })
	f.assertDemoFile(t, triggered, commit)
}

func (f *composedFixture) assertDemoFile(t *testing.T, run stateport.Run, commit string) {
	t.Helper()
	const file = ".oberth/demo.yaml"
	v := run.Admission
	if v.CommitSHA != commit || v.Ref != "refs/heads/jobs" || v.SelectedFile != file || v.SourceReceipt.File != file || run.Release {
		t.Fatal(run.ID, v.CommitSHA, v.Ref, v.SelectedFile, v.SourceReceipt.File, run.Release)
	}
	if workflowParameter(v.Workflow.Spec, "oberth-schedule") != "nightly" {
		t.Fatal("missing schedule name")
	}
	app, out, diag := f.revokeApplication(t)
	if code := app.run(t.Context(), []string{"run", "get", run.ID, "--json"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	var record apicontract.RunRecord
	if err := json.Unmarshal(out.Bytes(), &record); err != nil || record.SelectedFile != file || record.ScheduleEntry != "nightly" {
		t.Fatal(run.ID, err, record.SelectedFile, record.ScheduleEntry)
	}
}
