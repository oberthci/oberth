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

func TestMissingLeaseExpiryNamesItsRecord(t *testing.T) {
	s := testStore(t)
	seedViewFixture(t, s, viewClaimFixture{claim: "live"}, s.options.Clock().UTC())
	execute(t, s.writer, `UPDATE issue_leases SET value='{"lease_session":"ref","expires_at":null}'`)
	execute(t, s.writer, `INSERT INTO issue_sessions VALUES('session','{"Ref":"ref"}')`)
	_, err := s.LoadIssueSessions(t.Context())
	requireRecordFormat(t, err, leaseRecord)
}

func TestMissingLeaseRunFieldsNameTheirRecord(t *testing.T) {
	for _, change := range []string{
		`summary=json_remove(summary,'$.created_at')`,
		`origin=json_remove(origin,'$.actor')`,
		`origin=json_remove(origin,'$.trigger')`,
	} {
		t.Run(change, func(t *testing.T) {
			s, repos := planStatisticsFixture(t, 200)
			execute(t, s.writer, `UPDATE runs SET `+change+` WHERE id IN ('plan-1','plan-10')`)
			tx, err := s.readers.BeginTx(t.Context(), nil)
			requireOK(t, err)
			defer func() { requireOK(t, tx.Rollback()) }()
			members := claimMembers(repos...)
			_, err = readLeaseRuns(t.Context(), tx, members)
			requireRecordFormat(t, err, runRecord)
			_, err = statsClaimRunEnds(t.Context(), tx, members, s.options.Clock().UTC())
			requireRecordFormat(t, err, runRecord)
		})
	}
}
