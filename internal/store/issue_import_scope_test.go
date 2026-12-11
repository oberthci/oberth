package store

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueImportPreservesExistingCoveredIssue(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	run := deliveryRun(t, s, issueDeliveryRun{"review-release", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	// A valid stored covered manual issue is outside this import's record set.
	// It carries a live claim, so unintended closure also releases another worker.
	record := importReleaseBatch(1).Records[0]
	record.ID = 10
	old := record.Issue(model.IssueImportSource{SetSHA256: strings.Repeat("b", 64), Count: 1})
	requireOK(t, s.change(t.Context(), mutation{"administrator", "fixture", "issue", "10", nil}, func(tx *sql.Tx) error { return s.saveIssue(t.Context(), tx, &old, true) }))
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, stateport.IssueLockRequest{ID: old.ID, Owner: "worker"}))
	before, err := s.Issue(t.Context(), old.ID)
	requireOK(t, err)
	q := importReleaseBatch(2)
	_, err = s.ImportIssues(t.Context(), importAdmin(), q)
	requireOK(t, err)
	after, err := s.Issue(t.Context(), old.ID)
	requireOK(t, err)
	var events int
	requireOK(t, s.readers.QueryRow(`SELECT count(*) FROM events WHERE kind='issue.released' AND json_extract(value,'$.issue_id')=?`, old.ID).Scan(&events))
	t.Logf("outside imported set: before state=%s revision=%d claimed=%t; after state=%s revision=%d claimed=%t release_events=%d", before.State, before.Revision, before.Lock != nil, after.State, after.Revision, after.Lock != nil, events)
	if encode(before) != encode(after) || events != 0 {
		t.Fatal("import changed existing issue outside its record set")
	}
}
