package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueSessionRetirementKeepsCheckpointIdleBound(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	v := stateport.IssueSessionRecord{Ref: "earlier-generation", Last: now, ActiveThrough: now.Add(time.Minute)}
	requireOK(t, s.SaveIssueSession(t.Context(), "bridge", v, nil))
	loaded, err := s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if !loaded["bridge"].ActiveThrough.Equal(v.ActiveThrough) {
		t.Fatal("load lost checkpoint coverage", loaded)
	}
	issue := manualIssue(t, s)
	lock := model.IssueLock{SessionRef: v.Ref, Owner: "holder", Agent: "lane", ExpiresAt: now.Add(time.Hour)}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,0,1)`, issue.ID, encode(lock))
	requireOK(t, err)
	v.Ref, v.Last, v.ActiveThrough = "later-generation", now.Add(2*time.Hour), now.Add(2*time.Hour+time.Minute)
	requireOK(t, s.SaveIssueSession(t.Context(), "bridge", v, nil))
	var end string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT json_extract(value,'$.ended_at') FROM issue_leases WHERE issue_id=?`, issue.ID).Scan(&end))
	want := now.Add(time.Hour + time.Minute).UTC().Format(time.RFC3339Nano)
	if end != want {
		t.Fatalf("retired checkpoint end=%s want=%s", end, want)
	}
}
