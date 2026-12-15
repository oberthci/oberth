package service_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCancelSupersessionRecordsVisibleNewPush(t *testing.T) {
	for _, mode := range []string{"valid", "other ref", "hidden"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			f.seed(stepmodel.RunRunning)
			r := mustFixtureRun(t, f)
			next := r.Clone()
			next.ID, next.ObjectSHA, next.Sequence = strings.Repeat("b", 32), strings.Repeat("b", 40), r.Sequence+1
			if mode == "other ref" {
				next.Ref = "refs/heads/other"
			}
			if mode == "hidden" {
				next.Repo = "hidden/team/repo"
				f.store.native.SeedRepository(stateport.Repository{ID: 2, Upstream: "hidden", Name: "repo", Canonical: next.Repo})
			}
			f.store.native.SeedRun(next)
			call, err := f.s.PrepareRunCancel(t.Context(), apicontract.Caller{Actor: caller()}, apicontract.RunCancelArgs{ID: r.ID, SupersededBy: next.ID[:8]})
			if mode == "hidden" {
				requireCode(t, err, publicerr.NotFound)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = call(t.Context())
			if mode == "other ref" {
				requireCode(t, err, publicerr.Conflict)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertSupersessionAudit(t, f, next.ID)
		})
	}
}

func TestObservedHoldOfferRetainsHelperOpening(t *testing.T) {
	f, db, path, notice := realNoticeFixture(t)
	r, err := db.Run(t.Context(), notice.RunID)
	if err != nil {
		t.Fatal(err)
	}
	// Bind the exact native identity without invoking a hold reader.
	contracttest.BindCycleRun(t, db, r)
	notice.HeldSince, notice.SecondsAfterOpen = at(), 1200
	h := model.LiveHold{HeldNotice: notice, State: "held"}
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = reopenNoticeStore(t, f, path)
	rows, _, err := db.Audit(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	assertOpeningAudit(t, rows, notice)
}

func assertOpeningAudit(t *testing.T, rows []model.AuditAction, notice model.HeldNotice) {
	t.Helper()
	for _, row := range rows {
		if row.ResourceID != notice.RunID || row.Action != "run.assist" {
			continue
		}
		var a stateport.HoldAudit
		if err := json.Unmarshal([]byte(row.Details), &a); err != nil {
			t.Fatal(err)
		}
		if a.Kind == "offer" {
			if !a.HeldSince.Equal(notice.HeldSince) || a.TTLSeconds != 1200 {
				t.Fatal("opening metadata did not survive reopen", a)
			}
			return
		}
	}
	t.Fatal("opening receipt missing")
}

func assertSupersessionAudit(t *testing.T, f *fixture, id string) {
	t.Helper()
	found := false
	for _, row := range f.store.native.Audits() {
		if row.Action != "run.cancel" {
			continue
		}
		var details struct {
			SupersededBy string `json:"superseded_by"`
		}
		if err := json.Unmarshal([]byte(row.Details), &details); err != nil {
			t.Fatal(err)
		}
		found = details.SupersededBy == id && row.Actor == caller().Identity
	}
	if !found {
		t.Fatal("supersession target was dropped or not resolved")
	}
}
