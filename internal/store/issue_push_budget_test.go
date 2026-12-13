package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPushIssueBudgetRefusalPreservesReceive(t *testing.T) {
	for _, mode := range []string{"first link", "merged", "deleted"} {
		for _, run := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/run=%t", mode, run), func(t *testing.T) {
				checkPushIssueBudgetReceive(t, mode, run)
			})
		}
	}
}

func checkPushIssueBudgetReceive(t *testing.T, mode string, run bool) {
	t.Helper()
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	_, template := accepted(t, s, "budget-source")
	v := prepareFullPushIssue(t, s, mode)
	before := encode(v)
	b := claimBatch(v, "budget-push", "lane")
	q := &b.Received[0]
	q.Ref = fmt.Sprintf("refs/heads/fix/%d-a-longer-second-round-branch", v.ID)
	q.CommitSHA = new(q.ObjectSHA)
	if run {
		input := reacceptance(t, template, "budget-requested")
		input.Request = *q
		view := input.Prepared.View()
		view.Ref = q.Ref
		input.Prepared = sealView(t, view)
		b.Runs = []stateport.Acceptance{input}
	}
	now = now.Add(time.Second)
	if _, err := s.AcceptBatch(t.Context(), b); err != nil {
		t.Fatalf("optional claim lost a valid receive: %v", err)
	}
	lines, err := s.ReceiveClaims(t.Context(), b.ReceiveID)
	requireOK(t, err)
	want := fmt.Sprintf("issue full; not claimed; shorten text; oberth issue get %d", v.ID)
	if len(lines) != 1 || lines[0] != want || len(lines[0]) > 80 {
		t.Fatal("missing bounded budget refusal", lines)
	}
	assertBudgetReceive(t, s, b, run)
	after, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if encode(after) != before {
		t.Fatal("budget refusal changed original issue or lease")
	}
	head := independentHead(t, s.readers)
	replay, err := s.AcceptBatch(t.Context(), b)
	requireOK(t, err)
	if replay.Fresh || independentHead(t, s.readers) != head {
		t.Fatal("budget-refused claim replay wrote again")
	}
}

func prepareFullPushIssue(t *testing.T, s *Store, mode string) model.Issue {
	t.Helper()
	v := manualIssue(t, s)
	if mode != "first link" {
		old := claimBatch(v, "budget-first", "lane")
		acceptClaim(t, s, old, fmt.Sprintf("#%d claimed for 60m", v.ID))
		if mode == "merged" {
			promotion, pub := prepareClaimLanding(t, s, v.Repo, old.Received[0].Ref)
			requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
			requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, pub))
		} else {
			deleteRelinkBranch(t, s, old, "budget-delete")
		}
	}
	v, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	prospective := v.Clone()
	prospective.Revision++
	body := strings.Repeat("x", model.IssueBytes-8-len(encode(prospective.Content())))
	v, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: v.ID, Body: &body})
	requireOK(t, err)
	if n := len(encode(v.Content())); n != model.IssueBytes-8 {
		t.Fatalf("near-budget issue has %d bytes", n)
	}
	if mode != "merged" {
		requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "pusher"}, stateport.IssueLockRequest{ID: v.ID, Owner: "pusher", Agent: "lane"}))
		v, err = s.Issue(t.Context(), v.ID)
		requireOK(t, err)
	}
	return v
}

func assertBudgetReceive(t *testing.T, s *Store, b stateport.BatchAcceptance, requested bool) {
	t.Helper()
	runs, err := s.AcceptedRuns(t.Context(), b.ReceiveID)
	requireOK(t, err)
	want := 0
	if requested {
		want = 1
	}
	if len(runs) != want {
		t.Fatal("accepted receive lost its requested run", runs)
	}
	if requested {
		run, err := s.Run(t.Context(), "budget-requested")
		requireOK(t, err)
		if run.ID != runs[0].ID || run.Ref != b.Received[0].Ref {
			t.Fatal("receive did not persist the requested run", run)
		}
	}
}

func TestPushIssueWriteFailureStillRejectsReceive(t *testing.T) {
	for _, relink := range []bool{false, true} {
		t.Run(fmt.Sprintf("relink=%t", relink), func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			v := manualIssue(t, s)
			if relink {
				old := claimBatch(v, "first", "lane")
				acceptClaim(t, s, old, fmt.Sprintf("#%d claimed for 60m", v.ID))
				deleteRelinkBranch(t, s, old, "delete")
			}
			execute(t, s.writer, `CREATE TRIGGER reject_claim_edit BEFORE UPDATE ON issues BEGIN SELECT RAISE(ABORT,'claim write failure'); END`)
			before := databaseContents(t, s.readers)
			b := claimBatch(v, "failing-write", "lane")
			b.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-next", v.ID)
			if _, err := s.AcceptBatch(t.Context(), b); err == nil {
				t.Fatal("real database failure became an optional claim refusal")
			}
			if _, err := s.AcceptedRuns(t.Context(), b.ReceiveID); err == nil {
				t.Fatal("failed write left an accepted receive")
			}
			if databaseContents(t, s.readers) != before {
				t.Fatal("failed write retained a partial issue or receive")
			}
		})
	}
}
