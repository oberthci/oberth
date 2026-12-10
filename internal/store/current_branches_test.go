package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCurrentRefsExcludeDeletedAndSupersededFailures(t *testing.T) {
	s, live, newer, input := currentBranchFixture(t)
	f := stateport.RunFilter{CurrentRefs: true, Status: stepmodel.RunFailed, Limit: 1, Repositories: []string{live.Repo}, Since: live.CreatedAt.Add(-time.Hour)}
	rows, err := s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != live.ID {
		t.Fatal("only live latest failure belongs in view", rows)
	}
	groups, err := s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	if len(groups) != 1 || groups[0].Count != 1 {
		t.Fatal("only live latest failure counts", groups)
	}
	f.Cursor = live.ID
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("cursor resurrected failure", rows)
	}
	f.Cursor = ""
	f.Status = ""
	f.Since = time.Time{}
	f.LatestRepository = true
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 1 || rows[0].ID != newer.ID {
		t.Fatal("repository latest is not latest live branch", rows)
	}
	// A later received push, even without a run, revives the branch. Replay of
	// its older deletion must not roll liveness back.
	request := input.Request
	request.ReceiveID = "recreate"
	request.PreviousSHA = ""
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Received: []model.CIRequest{request}})
	requireOK(t, err)
	requireOK(t, recordDeletion(t, s, deletionForTest(input.Request)))
	f.LatestRepository = false
	f.Status = stepmodel.RunFailed
	f.Limit = 100
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 2 {
		t.Fatal("recreated branch is not live", rows)
	}
	f.CurrentRefs = false
	f.Status = ""
	rows, err = s.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 4 {
		t.Fatal("all runs lost history", rows)
	}
	reopened, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	f.CurrentRefs = true
	f.Status = stepmodel.RunFailed
	rows, err = reopened.Runs(t.Context(), f)
	requireOK(t, err)
	if len(rows) != 2 {
		t.Fatal("reopened store lost receive liveness", rows)
	}
	f.Repositories = []string{}
	groups, err = s.RunCountGroups(t.Context(), f)
	requireOK(t, err)
	if len(groups) != 0 {
		t.Fatal("empty scope broadened", groups)
	}
}

func currentBranchFixture(t *testing.T) (*Store, stateport.Run, stateport.Run, stateport.Acceptance) {
	s := testStore(t)
	live, _ := accepted(t, s, "live-failure")
	old, _ := accepted(t, s, "superseded-failure")
	newer, _ := accepted(t, s, "replacement-pass")
	deleted, input := accepted(t, s, "deleted-failure")
	// Give each branch its own history; a newer pass must hide an older failure.
	for id, ref := range map[string]string{deleted.ID: "refs/heads/deleted", live.ID: "refs/heads/live", old.ID: "refs/heads/replaced", newer.ID: "refs/heads/replaced"} {
		status := stepmodel.RunFailed
		if id == newer.ID {
			status = stepmodel.RunPassed
		}
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,status=?,summary=json_set(summary,'$.ref',?,'$.status',?) WHERE id=?`, ref, status, ref, status, id)
		requireOK(t, err)
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at',?) WHERE id=?`, live.CreatedAt.Add(-48*time.Hour).Format(timestampFormat), newer.ID)
	requireOK(t, err)
	input.Request.ReceiveID, input.Request.Ref = "delete-failure", "refs/heads/deleted"
	requireOK(t, recordDeletion(t, s, deletionForTest(input.Request)))
	return s, live, newer, input
}

func TestCurrentRefDeletionRollsBackWithReceiptAndIsSharedAcrossHandles(t *testing.T) {
	s := testStore(t)
	run, input := accepted(t, s, "atomic-receive")
	other, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, other.Close()) }()
	input.Request.ReceiveID = "atomic-delete"
	deletion := deletionForTest(input.Request)
	_, err = s.writer.ExecContext(t.Context(), `CREATE TEMP TRIGGER fail_receive BEFORE INSERT ON receives BEGIN SELECT RAISE(FAIL,'injected receipt failure'); END`)
	requireOK(t, err)
	if err = recordDeletion(t, s, deletion); err == nil {
		t.Fatal("receipt unexpectedly committed")
	}
	q := stateport.RunFilter{CurrentRefs: true, Limit: 100, Repositories: []string{run.Repo}}
	rows, err := other.Runs(t.Context(), q)
	requireOK(t, err)
	if len(rows) != 1 {
		t.Fatal("failed receipt hid current run", rows)
	}
	_, err = s.writer.ExecContext(t.Context(), `DROP TRIGGER fail_receive`)
	requireOK(t, err)
	requireOK(t, recordDeletion(t, s, deletion))
	rows, err = other.Runs(t.Context(), q)
	requireOK(t, err)
	if len(rows) != 0 {
		t.Fatal("other handle retained deleted run", rows)
	}
}
