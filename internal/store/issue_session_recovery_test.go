package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueSessionRecoveryUsesLatestUnendedRenewal(t *testing.T) {
	for _, mode := range []string{"renewed", "newer-saved-activity", "ended"} {
		t.Run(mode, func(t *testing.T) { checkSessionRenewalRecovery(t, mode) })
	}
}

func checkSessionRenewalRecovery(t *testing.T, mode string) {
	s := testStore(t)
	now := s.options.Clock()
	v := stateport.IssueSessionRecord{Ref: "generation", Last: now, Label: model.IssueSession{Owner: "holder", Agent: "lane", Host: "node"}}
	want := now.Add(81*time.Minute + time.Nanosecond)
	if mode == "newer-saved-activity" {
		v.Last = now.Add(90 * time.Minute)
		want = v.Last
	}
	if mode == "ended" {
		v.Ended = &now
		want = v.Last
	}
	requireOK(t, s.SaveIssueSession(t.Context(), "bridge", v, nil))
	before := encode(v)
	insertRecoveryClaims(t, s, v)
	got, err := s.LoadIssueSessions(t.Context())
	requireOK(t, err)
	if len(got) != 1 || !got["bridge"].Last.Equal(want) || encode(got["bridge"].Ended) != encode(v.Ended) {
		t.Fatalf("recovery changed end or lost latest activity: %+v wantLast=%v", got, want)
	}
	var raw string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issue_sessions WHERE id='bridge'`).Scan(&raw))
	if raw != before {
		t.Fatal("startup recovery wrote session activity")
	}
}

func insertRecoveryClaims(t *testing.T, s *Store, v stateport.IssueSessionRecord) {
	t.Helper()
	now := s.options.Clock()
	for _, kind := range []string{"earlier", "latest", "ended", "released", "other-ref", "other-label", "other-owner"} {
		issue := manualIssue(t, s)
		lock := model.IssueLock{SessionRef: v.Ref, Owner: "holder", Agent: "lane", Host: "node", ExpiresAt: now.Add(4 * time.Hour)}
		switch kind {
		case "earlier":
			lock.ExpiresAt = now.Add(80*time.Minute + model.IssueLeaseDuration)
		case "latest":
			lock.ExpiresAt = now.Add(81*time.Minute + time.Nanosecond + model.IssueLeaseDuration)
		case "ended":
			lock.EndedAt = &now
		case "other-ref":
			lock.SessionRef = "unrelated-generation"
		case "other-label":
			lock.Agent = "unrelated-lane"
		case "other-owner":
			lock.Owner = "unrelated-owner"
		}
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,1)`, issue.ID, encode(lock), kind == "released")
		requireOK(t, err)
	}
}
