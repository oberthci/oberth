package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestIssueLeaseMigrationScanOnlyObservesActiveWork(t *testing.T) {
	for _, tc := range []struct {
		state   model.IssueState
		status  model.IssueWorkStatus
		history bool
	}{
		{model.IssueOpen, model.IssueTodo, false},
		{model.IssueOpen, model.IssueReview, false},
		{model.IssueOpen, model.IssueActive, false},
		{model.IssueOpen, model.IssueTodo, true},
		{model.IssueOpen, model.IssueActive, true},
		{model.IssueClosed, model.IssueActive, false},
	} {
		name := string(tc.state) + "/" + string(tc.status)
		if tc.history {
			name += "/history"
		}
		t.Run(name, func(t *testing.T) {
			path, v, _ := legacyLeaseRecord(t, false)
			v.State, v.WorkStatus = tc.state, tc.status
			if tc.history {
				v.LastWorker, v.Lock = v.Lock, nil
			}
			before := encode(v)
			db := pool(path, "rw", testOptions(), 1)
			defer func() { requireOK(t, db.Close()) }()
			_, err := db.ExecContext(t.Context(), `UPDATE issues SET state=?,value=? WHERE id=90`, v.State, before)
			requireOK(t, err)
			requireOK(t, migrate(t.Context(), db, testOptions().Protocol, currentSchema()))
			var released, observed bool
			requireOK(t, db.QueryRowContext(t.Context(), `SELECT released,observed FROM issue_leases WHERE issue_id=90`).Scan(&released, &observed))
			want := tc.state == model.IssueOpen && tc.status == model.IssueActive
			if !released || observed != want {
				t.Fatalf("released history scan flag: released=%v observed=%v want=%v", released, observed, want)
			}
			var after string
			requireOK(t, db.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&after))
			if after != before {
				t.Fatal("migration rewrote authored issue")
			}
		})
	}
}
