package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestNullLeaseNamesItsRecordOnIssueAndList(t *testing.T) {
	for _, claim := range []string{"live", "ended"} {
		t.Run(claim, func(t *testing.T) {
			s := testStore(t)
			seedViewFixture(t, s, viewClaimFixture{claim: claim}, s.options.Clock().UTC())
			execute(t, s.writer, `UPDATE issue_leases SET value='null'`)
			var id int64
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT issue_id FROM issue_leases`).Scan(&id))
			_, err := s.Issue(t.Context(), id)
			requireRecordFormat(t, err, leaseRecord)
			scope := stateport.IssueScope{Upstreams: []string{"origin"}}
			_, err = s.ScopedIssues(t.Context(), scope, model.IssueFilter{State: "open", Limit: 20, Workspace: true})
			requireRecordFormat(t, err, leaseRecord)
		})
	}
}
