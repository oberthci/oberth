package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestReviewLinkedClaimRenewalIgnoresRefOrder(t *testing.T) {
	for _, linkedFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(linkedFirst), func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			first := claimBatch(v, "first", "lane")
			acceptClaim(t, s, first, fmt.Sprintf("#%d claimed for 60m", v.ID))
			now = now.Add(20 * time.Minute)
			b := claimBatch(v, "second", "lane")
			linked := b.Received[0]
			other := linked
			other.Ref = fmt.Sprintf("refs/heads/fix/%d-other", v.ID)
			b.Received = []model.CIRequest{other, linked}
			if linkedFirst {
				b.Received[0], b.Received[1] = linked, other
			}
			acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
			got, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if got.Lock.ExpiresAt != now.Add(time.Hour) {
				lines, e := s.ReceiveClaims(t.Context(), b.ReceiveID)
				requireOK(t, e)
				t.Fatalf("matching linked ref was pushed but lease did not renew; receipt=%v expires=%s want=%s", lines, got.Lock.ExpiresAt, now.Add(time.Hour))
			}
		})
	}
}

func TestPushClaimMultiRefDeduplicatesFinalResult(t *testing.T) {
	for _, mode := range []string{"all-refused", "duplicate-ids"} {
		t.Run(mode, func(t *testing.T) {
			checkMultiRefFinalResult(t, mode)
		})
	}
}

func checkMultiRefFinalResult(t *testing.T, mode string) {
	t.Helper()
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	first := claimBatch(v, "first", "lane")
	if mode == "duplicate-ids" {
		first.Received[0].Ref = fmt.Sprintf("refs/heads/fix/%d-%d-work", v.ID, v.ID)
	}
	acceptClaim(t, s, first, fmt.Sprintf("#%d claimed for 60m", v.ID))
	initial, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	now = now.Add(20 * time.Minute)
	b := claimBatch(v, "second", "lane")
	ref := b.Received[0]
	ref.Ref = first.Received[0].Ref
	other := ref
	other.Ref = fmt.Sprintf("refs/heads/fix/%d-other", v.ID)
	another := other
	another.Ref = fmt.Sprintf("refs/heads/fix/%d-again", v.ID)
	b.Received = []model.CIRequest{other, ref, another}
	want := fmt.Sprintf("#%d claimed for 60m", v.ID)
	audits := 1
	if mode == "all-refused" {
		b.Received = []model.CIRequest{other, another}
		want = publicerr.IssueClaimLine(v.ID, "branch differs")
		audits = 0
	}
	acceptClaim(t, s, b, want)
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	expires := now.Add(time.Hour)
	if audits == 0 {
		expires = initial.Lock.ExpiresAt
	}
	if got.Lock.ExpiresAt != expires || got.Lock.AcquiredAt != initial.Lock.AcquiredAt {
		t.Fatal("incorrect renewal", got.Lock)
	}
	var count int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE action='issue.lock' AND json_extract(details,'$.receive_id')=?`, b.ReceiveID).Scan(&count))
	if count != audits {
		t.Fatalf("claim audit count=%d want %d", count, audits)
	}
	// Replaying the whole receive cannot add another renewal or audit.
	now = now.Add(10 * time.Minute)
	acceptClaim(t, s, b, want)
	replay, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if replay.Lock.ExpiresAt != expires {
		t.Fatal("replay renewed", replay.Lock)
	}
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE action='issue.lock' AND json_extract(details,'$.receive_id')=?`, b.ReceiveID).Scan(&count))
	if count != audits {
		t.Fatalf("replay audit count=%d want %d", count, audits)
	}
}
