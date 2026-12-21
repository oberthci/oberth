package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestProofRetentionOrderAndBudgetSacrifice(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	newer := retainedPassedRun(t, f, "newer", 16)
	a := stateport.Action{Actor: "operator"}
	p := model.Promotion{ID: "promotion", Repo: f.run.Repo, SourceRunID: f.run.ID, SourceSHA: f.run.ObjectSHA, SourceRef: f.run.Ref, TargetRef: f.run.Ref, ResultSHA: f.run.ObjectSHA, Actor: a.Actor, Caller: actor.Actor{Identity: a.Actor}}
	archiveTestOK(t, f.db.PreparePromotion(t.Context(), a, p))
	archiveTestOK(t, f.db.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, RunID: f.run.ID, Status: model.PromotionPassed}))
	pub := model.Publication{ID: "publication", RunID: f.run.ID, Repo: f.run.Repo, Ref: f.run.Ref, ObjectSHA: f.run.ObjectSHA, CommitSHA: f.run.CommitSHA, PreviousSHA: new(strings.Repeat("b", 40)), Actor: a.Actor, PromotionID: p.ID}
	archiveTestOK(t, f.db.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: pub}))
	_, err := f.db.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: pub.ID})
	archiveTestOK(t, err)
	archiveTestOK(t, f.db.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: pub.ID, Attempt: 1, Delivered: true}))
	original := f.files(t)
	f.logs.BindRetention(16, f.db.LogRetentionCandidates)
	archiveTestOK(t, f.logs.EnforceRetention(t.Context()))
	proof, err := f.logs.Usage(t.Context(), f.run.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	ordinary, err := f.logs.Usage(t.Context(), newer.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	if proof.Trimmed || !ordinary.Trimmed {
		t.Fatal("proof did not outlive newer unprotected body", proof, ordinary)
	}
	reason, err := f.db.LogProtection(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if reason != "promoted proof protects logs" {
		t.Fatal(reason)
	}
	f.logs.BindRetention(1, f.db.LogRetentionCandidates)
	archiveTestOK(t, f.logs.EnforceRetention(t.Context()))
	proof, err = f.logs.Usage(t.Context(), f.run.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	if !proof.Trimmed || proof.Body.Logical != 0 || proof.Index.Logical == 0 {
		t.Fatal("proof did not yield to hard budget", proof)
	}
	index, err := os.ReadFile(filepath.Join(f.directory, f.run.ID+".index.json"))
	archiveTestOK(t, err)
	if string(index) != original[1] {
		t.Fatal("proof eviction changed index")
	}
	evicted, err := f.db.ProofLogsEvicted(t.Context())
	archiveTestOK(t, err)
	if !evicted {
		t.Fatal("durable proof sacrifice missing")
	}
	reopened, err := store.Open(t.Context(), f.db.path, purgeStoreOptions())
	archiveTestOK(t, err)
	evicted, err = reopened.ProofLogsEvicted(t.Context())
	archiveTestOK(t, err)
	archiveTestOK(t, reopened.Close())
	if !evicted {
		t.Fatal("restart lost proof sacrifice warning")
	}
	assertProtectedProofStatus(t, f)
}

func assertProtectedProofStatus(t *testing.T, f purgeComposition) {
	t.Helper()
	// Exercise the existing public status row with the same store and body owner.
	statusFixture, _ := archiveTransferFixture(t)
	statusFixture.o.c.store = f.db.Store
	statusFixture.o.c.logs = f.logs
	rows := settingsRows{}
	rows.logRetention(t.Context(), serverAdministration{statusFixture.o})
	for _, row := range rows.values {
		if row.Name == "log retention warning" {
			if row.Value != "Protected proof logs evicted; raise logs.retention_budget_bytes." {
				t.Fatal(row)
			}
			return
		}
	}
	t.Fatal("status omitted warning")
}
