package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

// A resumed repair is accepted without a push, so it names no issues itself.
func TestResumedRepairKeepsTheIssuesOfItsRun(t *testing.T) {
	s := testStore(t)
	before, input := resumeAcceptance(t, s)
	issue := manualIssue(t, s)
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO run_issue_mentions VALUES(?,?,0)`, before.ID, encode([]int64{issue.ID}))
	requireOK(t, err)
	if _, live := runOfIssue(t, s, issue.ID); live {
		t.Fatal("the ended run still shows work")
	}
	next, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	if run, live := runOfIssue(t, s, issue.ID); !live || run != next.ID {
		t.Fatalf("issue shows run %q, live %t; want %s", run, live, next.ID)
	}
}

func runOfIssue(t *testing.T, s *Store, id int64) (string, bool) {
	t.Helper()
	v, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, id)
	requireOK(t, err)
	return v.RunID, v.RunLive
}
