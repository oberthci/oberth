package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func claimBatch(v model.Issue, id, label string) stateport.BatchAcceptance {
	who := actor.Actor{Identity: "pusher", AuthMethod: "ssh", Scope: []string{"origin"}}
	q := model.CIRequest{ReceiveID: id, Repo: v.Repo, Ref: fmt.Sprintf("refs/heads/fix/%d-work", v.ID), Actor: who, ObjectSHA: strings.Repeat("a", 40), Trigger: model.TriggerBranch}
	return stateport.BatchAcceptance{ReceiveID: id, Repository: v.Repo, Actor: who, ClaimAgent: label, Received: []model.CIRequest{q}}
}

func acceptClaim(t *testing.T, s *Store, b stateport.BatchAcceptance, want string) {
	t.Helper()
	_, err := s.AcceptBatch(t.Context(), b)
	requireOK(t, err)
	lines, err := s.ReceiveClaims(t.Context(), b.ReceiveID)
	requireOK(t, err)
	if len(lines) != 1 || lines[0] != want || len(lines[0]) > 80 {
		t.Fatalf("claim receipt: %q, want %q", lines, want)
	}
}

func assertPushIssueEvents(t *testing.T, s *Store, v model.Issue, kinds ...model.EventKind) {
	t.Helper()
	page, err := s.Events(t.Context(), stateport.EventFilter{
		InitialHistory: true, Limit: 20, Repositories: []string{v.Repo},
		Kinds: []model.EventKind{model.EventIssueLeased, model.EventIssueReleased},
	})
	requireOK(t, err)
	if len(page.Events) != len(kinds) {
		t.Fatalf("issue events = %+v, want %v", page.Events, kinds)
	}
	for i, event := range page.Events {
		if event.Kind != string(kinds[i]) || event.IssueID != v.ID || event.Repo != v.Repo || event.Ref != v.Branch {
			t.Fatalf("event %d = %+v, want %s for issue %d on %s", i, event, kinds[i], v.ID, v.Branch)
		}
	}
}

func TestPushClaimBindsRepository(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s).Canonical
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "unlinked task", Upstream: "origin"})
	requireOK(t, err)
	target := v
	target.Repo = repo
	b := claimBatch(target, "claim-unlinked", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{repo}}, v.ID)
	requireOK(t, err)
	if got.Repo != repo || got.Upstream != v.Upstream || got.Branch != b.Received[0].Ref || got.Lock == nil || got.Lock.Owner != b.Actor.Identity || got.Revision != v.Revision+1 {
		t.Fatal("push did not bind and claim the issue", got)
	}
	assertPushIssueEvents(t, s, got, model.EventIssueLeased)
}

func TestPushClaimRequiresAccessToUnlinkedIssue(t *testing.T) {
	for _, tt := range []struct {
		name  string
		kind  model.IssueKind
		scope string
	}{
		{"repository-only", model.IssueManual, "origin/team/repo"},
		{"milestone", model.IssueMilestone, "origin"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			repo := atomicRepository(t, s).Canonical
			v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: tt.kind, Title: "upstream work", Upstream: "origin"})
			requireOK(t, err)
			target := v
			target.Repo = repo
			b := claimBatch(target, "claim-upstream", "lane")
			b.Actor.Scope = []string{tt.scope}
			b.Received[0].Actor = b.Actor
			acceptClaim(t, s, b, fmt.Sprintf("#%d no access", v.ID))
			got, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if encode(got) != encode(v) {
				t.Fatal("push changed a refused issue", got)
			}
		})
	}
}

func TestPushClaimStartsRenewsReplaysAndExpires(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	b := claimBatch(v, "push-one", "lane")
	line := fmt.Sprintf("#%d claimed for 60m", v.ID)
	acceptClaim(t, s, b, line)
	first, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if first.Branch != b.Received[0].Ref || first.Lock == nil || first.Lock.Owner != b.Actor.Identity || first.Lock.Agent != "lane" || first.Revision != v.Revision+1 {
		t.Fatal("push did not link and claim", first)
	}
	now = now.Add(20 * time.Minute)
	acceptClaim(t, s, b, line)
	replay, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if replay.Lock.ExpiresAt != first.Lock.ExpiresAt {
		t.Fatal("replay renewed claim")
	}
	b.ReceiveID = "push-two"
	b.Received[0].ReceiveID = b.ReceiveID
	acceptClaim(t, s, b, line)
	renewed, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if renewed.Lock.ExpiresAt != now.Add(time.Hour) || renewed.Lock.AcquiredAt != first.Lock.AcquiredAt || renewed.Revision != first.Revision || renewed.UpdatedAt != first.UpdatedAt {
		t.Fatal("renew changed authored facts or failed", renewed)
	}
	assertPushIssueEvents(t, s, renewed, model.EventIssueLeased)
	assertPushClaimExpiry(t, s, b, now)
}

func assertPushClaimExpiry(t *testing.T, s *Store, b stateport.BatchAcceptance, now time.Time) {
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	now = now.Add(time.Hour)
	fresh.options.Clock = func() time.Time { return now }
	head := independentHead(t, s.readers)
	page, err := fresh.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 0 || len(page.LeaseAgents) != 0 || independentHead(t, s.readers) != head {
		t.Fatal("claim did not expire read-only", page)
	}
	ids, _ := model.FixBranchIssues(b.Received[0].Ref)
	acceptClaim(t, fresh, b, fmt.Sprintf("#%d claimed for 60m", ids[0]))
	if independentHead(t, s.readers) != head {
		t.Fatal("replay after restart wrote")
	}
}

func TestPushClaimRefusalsAndNonFixControls(t *testing.T) {
	for _, mode := range []string{"foreign-repo", "scope", "held", "closed", "branch", "non-fix", "tag", "numeric-only", "id-in-slug"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			v := manualIssue(t, s)
			b, reason := configureClaimRefusal(t, s, v, mode)
			before, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			_, err = s.AcceptBatch(t.Context(), b)
			requireOK(t, err)
			after, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if encode(before) != encode(after) {
				t.Fatalf("refusal changed issue: %s => %s", encode(before), encode(after))
			}
			if reason != "" {
				lines, err := s.ReceiveClaims(t.Context(), b.ReceiveID)
				requireOK(t, err)
				if len(lines) != 1 || lines[0] != publicerr.IssueClaimLine(v.ID, reason) {
					t.Fatal(lines)
				}
			}
		})
	}
}

func configureClaimRefusal(t *testing.T, s *Store, v model.Issue, mode string) (stateport.BatchAcceptance, string) {
	b := claimBatch(v, "attempt", "lane")
	reason := ""
	switch mode {
	case "foreign-repo":
		_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: v.ID, Repo: new("origin/team/other")})
		requireOK(t, err)
		reason = "other repository"
	case "scope":
		b.Actor.Scope = []string{"private"}
		b.Received[0].Actor = b.Actor
		reason = "no access"
	case "held":
		requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "other"}, stateport.IssueLockRequest{ID: v.ID, Owner: "other", Agent: "lane"}))
		reason = "locked by another agent"
	case "closed":
		requireOK(t, s.CloseIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
		reason = "closed"
	case "branch":
		_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: v.ID, Branch: new("different")})
		requireOK(t, err)
		reason = "branch differs"
	case "non-fix":
		b.Received[0].Ref = "refs/heads/topic"
	case "tag":
		b.Received[0].Ref = fmt.Sprintf("refs/tags/fix/%d-work", v.ID)
	case "numeric-only":
		b.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d", v.ID)
	case "id-in-slug":
		b.Received[0].Ref = fmt.Sprintf("refs/heads/fix/999-slug-%d", v.ID)
	}
	return b, reason
}

func TestPushClaimEndsOnHandoffReleaseAndDeletion(t *testing.T) {
	for _, mode := range []string{"close", "release", "delete"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			v := manualIssue(t, s)
			b := claimBatch(v, "first", "lane")
			acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
			a := stateport.Action{Actor: "pusher", IssueSession: model.IssueSession{Agent: "lane"}}
			switch mode {
			case "close":
				v.Revision++
				requireOK(t, s.CloseIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
			case "release":
				requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor, Agent: "lane", Release: true}))
			case "delete":
				q := b.Received[0]
				q.ReceiveID = "delete"
				q.PreviousSHA = q.ObjectSHA
				q.ObjectSHA = ""
				deletion := stateport.BranchDeletion{Request: q, Publication: model.Publication{ID: "delete", Repo: q.Repo, Ref: q.Ref, Actor: q.Actor.Identity, PreviousSHA: new(q.PreviousSHA)}}
				_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}, Deletions: []stateport.BranchDeletion{deletion}})
				requireOK(t, err)
			}
			got, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if got.Lock != nil || got.LastWorker == nil || got.LastWorker.EndedAt == nil {
				t.Fatal("claim did not end", got)
			}
			page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{Limit: 20})
			requireOK(t, err)
			if len(page.LeaseAgents) != 0 {
				t.Fatal("ended claim counted", page.LeaseAgents)
			}
			if mode == "delete" {
				assertPushIssueEvents(t, s, got, model.EventIssueLeased, model.EventIssueReleased)
			}
		})
	}
}

func TestPushClaimRunLivenessAndMergedEnd(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	b := claimBatch(v, "first", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	now = now.Add(time.Second)
	r, _ := accepted(t, s, "holder-run")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor','pusher','$.trigger','branch') WHERE id=?`, b.Received[0].Ref, r.ID)
	requireOK(t, err)
	now = now.Add(2 * time.Hour)
	scope := stateport.IssueScope{}
	got, err := s.ScopedIssue(t.Context(), scope, v.ID)
	requireOK(t, err)
	if got.Lock == nil || !got.Lock.Live(now) || !got.Lock.RunLive {
		t.Fatal("queued run did not keep push claim", got)
	}
	q := stateport.IssueLockRequest{ID: v.ID, Owner: b.Actor.Identity, Agent: b.ClaimAgent}
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: q.Owner}, q))
	renewed, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if renewed.Lock == nil || !renewed.Lock.FromPush || !renewed.Lock.AcquiredAt.Equal(got.Lock.AcquiredAt) {
		t.Fatal("run-backed renewal changed the original push claim", renewed.Lock)
	}
	// A delivered promotion ends even the renewed claim.
	p := model.Promotion{ID: "merged", Repo: v.Repo, SourceRef: b.Received[0].Ref, TargetRef: "refs/heads/main", ResultSHA: "merged-result", Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "merged-pub", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	// Missing source run yields no floored proof; bind its exact source evidence.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE promotions SET value=json_set(value,'$.source_run_id',?,'$.source_sha',?) WHERE id=?`, r.ID, *r.CommitSHA, p.ID)
	requireOK(t, err)
	// Reopen so the evidence cache observes the complete recorded promotion.
	fresh, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, fresh.Close()) }()
	head := independentHead(t, s.readers)
	got, err = fresh.ScopedIssue(t.Context(), scope, v.ID)
	requireOK(t, err)
	if got.Lock == nil || got.Lock.Live(now) {
		t.Fatal("merged branch kept claim", got.Lock)
	}
	if independentHead(t, s.readers) != head {
		t.Fatal("merge observation wrote")
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status=? WHERE id=?`, stepmodel.RunPassed, r.ID)
	requireOK(t, err)
}

func TestPushClaimsDistinctKeysAndAtomicRefusal(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	one, two := manualIssue(t, s), manualIssue(t, s)
	b := claimBatch(one, "multi", "lane")
	b.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-%d-work", one.ID, two.ID)
	_, err := s.AcceptBatch(t.Context(), b)
	requireOK(t, err)
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{View: "in-progress", Limit: 1})
	requireOK(t, err)
	if page.Total != 2 || len(page.LeaseAgents) != 1 {
		t.Fatal("same pusher key counted twice", page)
	}
	changed := b
	changed.ClaimAgent = "different"
	if _, err := s.AcceptBatch(t.Context(), changed); err == nil {
		t.Fatal("replay changed claim label")
	}
	third := manualIssue(t, s)
	fail := claimBatch(third, "rollback", "lane")
	_, err = s.writer.ExecContext(t.Context(), `CREATE TRIGGER refuse_claim BEFORE INSERT ON issue_leases WHEN NEW.issue_id=`+formatID(third.ID)+` BEGIN SELECT RAISE(ABORT,'claim write refused'); END`)
	requireOK(t, err)
	if _, err := s.AcceptBatch(t.Context(), fail); err == nil {
		t.Fatal("claim failure committed receive")
	}
	after, err := s.Issue(t.Context(), third.ID)
	requireOK(t, err)
	if after.Branch != "" || after.Lock != nil || after.Revision != third.Revision {
		t.Fatal("claim failure partially linked issue", after)
	}
	if _, err := s.AcceptedRuns(t.Context(), fail.ReceiveID); err == nil {
		t.Fatal("failed claim left receive receipt")
	}
}

func TestPushClaimConcurrentPushersCannotSteal(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	v := manualIssue(t, s)
	first, second := claimBatch(v, "one", "one"), claimBatch(v, "two", "two")
	second.Actor.Identity = "other"
	second.Received[0].Actor = second.Actor
	errors := make(chan error, 2)
	for _, b := range []stateport.BatchAcceptance{first, second} {
		go func() { _, err := s.AcceptBatch(t.Context(), b); errors <- err }()
	}
	requireOK(t, <-errors)
	requireOK(t, <-errors)
	lines, err := s.ReceiveClaims(t.Context(), first.ReceiveID)
	requireOK(t, err)
	other, err := s.ReceiveClaims(t.Context(), second.ReceiveID)
	requireOK(t, err)
	joined := strings.Join(append(lines, other...), "\n")
	if strings.Count(joined, "claimed for 60m") != 1 || strings.Count(joined, "locked by another agent") != 1 {
		t.Fatal("concurrent pushes stole claim", joined)
	}
}

func TestPushClaimHostBindingAndReplay(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	v := manualIssue(t, s)
	b := claimBatch(v, "host-bound", "lane")
	b.ClaimHost = "local"
	claimed := fmt.Sprintf("#%d claimed for 60m", v.ID)
	acceptClaim(t, s, b, claimed)
	first, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if first.Lock.Host != "local" {
		t.Fatal("claim lost session host", first.Lock)
	}
	for _, mode := range []string{"host", "agent", "owner"} {
		t.Run(mode, func(t *testing.T) {
			changed := claimBatch(v, "changed-"+mode, "lane")
			changed.ClaimHost = b.ClaimHost
			switch mode {
			case "host":
				changed.ClaimHost = "other"
			case "agent":
				changed.ClaimAgent = "other"
			case "owner":
				changed.Actor.Identity = "other"
				changed.Received[0].Actor = changed.Actor
			}
			acceptClaim(t, s, changed, fmt.Sprintf("#%d locked by another agent", v.ID))
			got, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if got.Lock.Session() != first.Lock.Session() || got.Lock.ExpiresAt != first.Lock.ExpiresAt {
				t.Fatal("foreign key altered claim", got.Lock)
			}
		})
	}
	changed := b
	changed.ClaimHost = "other"
	if _, err := s.AcceptBatch(t.Context(), changed); err == nil {
		t.Fatal("receive replay changed session host")
	}
	invalid := claimBatch(v, "invalid-host", "lane")
	invalid.ClaimHost = "bad\nhost"
	if _, err := s.AcceptBatch(t.Context(), invalid); err == nil {
		t.Fatal("invalid batch session host accepted")
	}
	reopened, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	acceptClaim(t, reopened, b, claimed)
	changed.ClaimHost = "other"
	if _, err := reopened.AcceptBatch(t.Context(), changed); err == nil {
		t.Fatal("restart lost immutable host binding")
	}
}
