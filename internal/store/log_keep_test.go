package store

import (
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProofReviewRetentionWindow(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "proof")
	requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	_, err := s.writer.ExecContext(t.Context(), `INSERT INTO receive_heads VALUES(?,?,?,'[]',0)`, r.RepositoryID, r.Ref, r.ObjectSHA)
	requireOK(t, err)
	reason, err := s.LogProtection(t.Context(), r.ID)
	requireOK(t, err)
	if reason != "branch review protects logs" {
		t.Fatal(reason)
	}
	snapshot, err := s.LogProtectionSnapshot(t.Context())
	requireOK(t, err)
	if !snapshot[r.ID] {
		t.Fatal("preview omitted proof")
	}
	// A tested promotion without a delivered publication has not moved the head.
	a := stateport.Action{Actor: "operator"}
	p := model.Promotion{ID: "not-delivered", Repo: r.Repo, SourceRunID: r.ID, ResultSHA: r.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
	requireOK(t, s.PreparePromotion(t.Context(), a, p))
	requireOK(t, s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}))
	checkProofProtection(t, s, r.ID, "branch review protects logs")
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now.Add(24*time.Hour - time.Nanosecond) }
	checkProofProtection(t, s, r.ID, "branch review protects logs")
	s.options.Clock = func() time.Time { return now.Add(24 * time.Hour) }
	reason, err = s.LogProtection(t.Context(), r.ID)
	requireOK(t, err)
	if reason != "archive eligibility unknown" {
		t.Fatal("review window did not expire", reason)
	}
}

func checkProofProtection(t *testing.T, s *Store, id, want string) {
	t.Helper()
	reason, err := s.LogProtection(t.Context(), id)
	requireOK(t, err)
	if reason != want {
		t.Fatalf("%s: %q, want %q", id, reason, want)
	}
	var frozen string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT coalesce((SELECT max(reason) FROM (`+frozenProofProtectionSQL+`) WHERE id=?),?)`, append(s.proofLogCutoffs(), id, archiveEligibilityUnknown)...).Scan(&frozen))
	if frozen != want {
		t.Fatalf("%s: frozen set %q, want %q", id, frozen, want)
	}
	snapshot, err := s.LogProtectionSnapshot(t.Context())
	requireOK(t, err)
	if snapshot[id] != (want != archiveEligibilityUnknown) {
		t.Fatal("snapshot disagrees", id, snapshot)
	}
}

func TestPromotedProofRetentionAfterDelivery(t *testing.T) {
	s := testStore(t)
	source, _ := accepted(t, s, "source")
	result, _ := accepted(t, s, "result")
	for _, r := range []stateport.Run{source, result} {
		requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	}
	a := stateport.Action{Actor: "operator"}
	p := model.Promotion{ID: "promotion", Repo: result.Repo, SourceRunID: source.ID, SourceSHA: source.ObjectSHA, SourceRef: source.Ref, TargetRef: result.Ref, ResultSHA: result.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
	requireOK(t, s.PreparePromotion(t.Context(), a, p))
	requireOK(t, s.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, RunID: result.ID, Status: model.PromotionPassed}))
	pub := publicationIntent(result)
	pub.Publication.PromotionID = p.ID
	requireOK(t, s.PreparePublication(t.Context(), a, pub))
	_, err := s.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: pub.Publication.ID})
	requireOK(t, err)
	requireOK(t, s.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: pub.Publication.ID, Attempt: 1, Delivered: true}))
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	now = now.Add(30 * 24 * time.Hour)
	for _, r := range []stateport.Run{source, result} {
		checkProofProtection(t, s, r.ID, "promoted proof protects logs")
	}
	// Only an actual later delivery replaces the protected head. Model a new
	// delivery fact; a failed delivery of the same ref must leave the head alone.
	other := model.Publication{ID: "replacement", Repo: result.Repo, Ref: result.Ref, ObjectSHA: strings.Repeat("c", 40), UpdatedAt: now, Status: model.PublicationFailed}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO publications VALUES(?,?,NULL,?,?)`, other.ID, result.RepositoryID, other.Status, encode(other))
	requireOK(t, err)
	checkProofProtection(t, s, source.ID, "promoted proof protects logs")
	_, err = s.writer.ExecContext(t.Context(), `UPDATE publications SET status='delivered' WHERE id=?`, other.ID)
	requireOK(t, err)
	now = now.Add(7*24*time.Hour - time.Second)
	checkProofProtection(t, s, source.ID, "promoted proof protects logs")
	now = now.Add(time.Second)
	for _, r := range []stateport.Run{source, result} {
		checkProofProtection(t, s, r.ID, archiveEligibilityUnknown)
	}
	other.ID, other.ObjectSHA, other.UpdatedAt = "restored", result.ObjectSHA, now
	other.Status = model.PublicationDelivered
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO publications VALUES(?,?,NULL,?,?)`, other.ID, result.RepositoryID, other.Status, encode(other))
	requireOK(t, err)
	checkProofProtection(t, s, source.ID, "promoted proof protects logs")
	now = now.Add(24 * time.Hour)
	other.ID, other.ObjectSHA, other.UpdatedAt = "replaced-again", strings.Repeat("d", 40), now
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO publications VALUES(?,?,NULL,?,?)`, other.ID, result.RepositoryID, other.Status, encode(other))
	requireOK(t, err)
	checkProofProtection(t, s, source.ID, "promoted proof protects logs")
	now = now.Add(7 * 24 * time.Hour)
	checkProofProtection(t, s, source.ID, archiveEligibilityUnknown)
}

func TestProofReviewRequiresLiveUnassistedHead(t *testing.T) {
	for _, kind := range []string{"failed", "assisted", "held", "resumed", "deleted", "moved", "tag"} {
		t.Run(kind, func(t *testing.T) {
			s := testStore(t)
			r, _ := accepted(t, s, "proof")
			requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
			_, err := s.writer.ExecContext(t.Context(), `INSERT INTO receive_heads VALUES(?,?,?,'[]',0)`, r.RepositoryID, r.Ref, r.ObjectSHA)
			requireOK(t, err)
			query := map[string]string{
				"failed":   `UPDATE runs SET status='failed'`,
				"assisted": `UPDATE runs SET origin=json_set(origin,'$.assisted',json('true'))`,
				"held":     `UPDATE runs SET origin=json_set(origin,'$.hold_excluded',json('true'))`,
				"resumed":  `UPDATE runs SET origin=json_set(origin,'$.resumed_from','earlier')`,
				"deleted":  `UPDATE receive_heads SET deleted=1`,
				"moved":    `UPDATE receive_heads SET object_sha='another'`,
				"tag":      `UPDATE runs SET ref='refs/tags/example'`,
			}[kind]
			_, err = s.writer.ExecContext(t.Context(), query)
			requireOK(t, err)
			checkProofProtection(t, s, r.ID, archiveEligibilityUnknown)
		})
	}
}

func TestProofRetentionCandidatesPriorityAndAge(t *testing.T) {
	s := testStore(t)
	for i, id := range []string{"proof-old", "plain-old", "proof-new", "plain-new"} {
		r, _ := accepted(t, s, id)
		requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
		ref := "refs/heads/" + id
		at := s.options.Clock().Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,archive_handoff='fixture',summary=json_set(summary,'$.ref',?,'$.finished_at',?) WHERE id=?`, ref, ref, at, id)
		requireOK(t, err)
		if strings.HasPrefix(id, "proof") {
			_, err = s.writer.ExecContext(t.Context(), `INSERT INTO receive_heads VALUES(?,?,?,'[]',0)`, r.RepositoryID, ref, r.ObjectSHA)
			requireOK(t, err)
		}
	}
	ids, err := s.LogRetentionCandidates(t.Context())
	requireOK(t, err)
	want := []string{"plain-old", "plain-new", "proof-old", "proof-new"}
	if !slices.Equal(ids, want) {
		t.Fatalf("priority/age: %v, want %v", ids, want)
	}
	// Proof priorities do not expand explicit purge or bypass existing authority.
	checkProofProtection(t, s, "proof-old", "branch review protects logs")
	requireOK(t, s.BeginPurge(t.Context(), stateport.Action{Actor: "operator"}, "proof-old", "manual"))
}
