package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLegacyPurgeProtectionOrdering(t *testing.T) {
	for _, winner := range []string{"publication", "purge"} {
		t.Run(winner, func(t *testing.T) {
			s := testStore(t)
			r := purgePassedRun(t, s)
			a := stateport.Action{Actor: "operator"}
			if winner == "publication" {
				requireOK(t, s.PreparePublication(t.Context(), a, publicationIntent(r)))
				head := independentHead(t, s.readers)
				requireCode(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"), publicerr.Conflict)
				requireCode(t, func() error { _, err := s.PurgeReceipt(t.Context(), r.ID); return err }(), publicerr.NotFound)
				if independentHead(t, s.readers) != head {
					t.Fatal("refused purge changed audit")
				}
				return
			}
			requireOK(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"))
			head := independentHead(t, s.readers)
			requireCode(t, s.PreparePublication(t.Context(), a, publicationIntent(r)), publicerr.Conflict)
			if independentHead(t, s.readers) != head {
				t.Fatal("refused publication changed audit")
			}
			requireOK(t, s.FinishPurge(t.Context(), a, r.ID, "receipt"))
			head = independentHead(t, s.readers)
			for range 2 {
				requireOK(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"))
				requireOK(t, s.FinishPurge(t.Context(), a, r.ID, "receipt"))
			}
			if independentHead(t, s.readers) != head {
				t.Fatal("repeated acknowledgement duplicated audit")
			}
			// Ordinary publication can use the retained passing facts.
			requireOK(t, s.PreparePublication(t.Context(), a, publicationIntent(r)))
			requireOK(t, s.FinishPurge(t.Context(), a, r.ID, "receipt"))
		})
	}
}

func purgePassedRun(t *testing.T, s *Store) stateport.Run {
	t.Helper()
	r, _ := accepted(t, s, "run")
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	return r
}

func TestPurgeProtectionRetryAndPromotion(t *testing.T) {
	for _, kind := range []string{"retry", "promotion"} {
		for _, winner := range []string{"protection", "purge"} {
			t.Run(kind+"/"+winner, func(t *testing.T) {
				s := testStore(t)
				r := purgePassedRun(t, s)
				a := stateport.Action{Actor: "operator"}
				protect := purgeProtectionCreator(t, s, r, kind)
				if winner == "protection" {
					requireOK(t, protect())
					requireCode(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"), publicerr.Conflict)
					return
				}
				requireOK(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"))
				head := independentHead(t, s.readers)
				requireCode(t, protect(), publicerr.Conflict)
				if independentHead(t, s.readers) != head {
					t.Fatal("refusal wrote an audit")
				}
			})
		}
	}
}

func purgeProtectionCreator(t *testing.T, s *Store, r stateport.Run, kind string) func() error {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	if kind == "promotion" {
		p := model.Promotion{ID: "promotion", Repo: r.Repo, SourceRunID: r.ID, SourceSHA: r.ObjectSHA, ResultSHA: r.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
		return func() error { return s.PreparePromotion(t.Context(), a, p) }
	}
	requireOK(t, s.PreparePublication(t.Context(), a, publicationIntent(r)))
	_, err := s.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: "publication"})
	requireOK(t, err)
	requireOK(t, s.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: "publication", Attempt: 1}))
	return func() error {
		return s.RetryPublication(t.Context(), a, stateport.PublicationAttempt{ID: "publication", ExpectedAttempts: 1})
	}
}

func TestPurgeFenceRejectsResumeAndUnknownLineage(t *testing.T) {
	for _, completed := range []bool{false, true} {
		s := testStore(t)
		r, input := resumeAcceptance(t, s)
		a := stateport.Action{Actor: "operator"}
		requireOK(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"))
		if completed {
			requireOK(t, s.FinishPurge(t.Context(), a, r.ID, "receipt"))
		}
		head := independentHead(t, s.readers)
		_, err := acceptForTest(t.Context(), s, input)
		requireCode(t, err, publicerr.Conflict)
		if independentHead(t, s.readers) != head {
			t.Fatal("refused resume committed partial facts")
		}
	}
	for _, parent := range []string{"missing", "run"} {
		s := testStore(t)
		r := purgePassedRun(t, s)
		r.Origin.ResumedFrom = parent
		body, err := json.Marshal(r.Origin)
		requireOK(t, err)
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=? WHERE id=?`, string(body), r.ID)
		requireOK(t, err)
		tx, err := s.writer.BeginTx(t.Context(), nil)
		requireOK(t, err)
		requireCode(t, archiveAvailable(t.Context(), tx, r.ID, true), publicerr.Conflict)
		requireOK(t, tx.Rollback())
	}
}

func TestPurgeFencePreservesResumeSources(t *testing.T) {
	s := testStore(t)
	r, input := resumeAcceptance(t, s)
	child, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	requireCode(t, s.BeginPurge(t.Context(), stateport.Action{Actor: "operator"}, r.ID, "receipt"), publicerr.Conflict)
	if !strings.Contains(child.Origin.ResumedFrom, r.ID) {
		t.Fatal("fixture lost its source")
	}
}

func TestLegacyPurgeCannotOverrideProtection(t *testing.T) {
	s := testStore(t)
	r := purgePassedRun(t, s)
	a := stateport.Action{Actor: "operator"}
	requireOK(t, s.PreparePublication(t.Context(), a, publicationIntent(r)))
	// A restored pending intent is not proof that removal is safe.
	execute(t, s.writer, `INSERT INTO purge(run_id,receipt,completed) VALUES('run','receipt',0)`)
	head := independentHead(t, s.readers)
	requireCode(t, s.BeginPurge(t.Context(), a, r.ID, "receipt"), publicerr.Conflict)
	requireCode(t, s.FinishPurge(t.Context(), a, r.ID, "receipt"), publicerr.Conflict)
	receipt, err := s.PurgeReceipt(t.Context(), r.ID)
	requireOK(t, err)
	if receipt.Completed || independentHead(t, s.readers) != head {
		t.Fatal("pending receipt overrode current protection", receipt)
	}
}
