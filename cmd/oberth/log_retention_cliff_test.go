package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRetentionProtectedBodiesContributeBudgetPressure(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	_, err := f.db.sql.ExecContext(t.Context(), `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome) VALUES('run',1,'build','operator','uid','node','pod',1,'2026-11-16T12:00:00Z','2026-11-16T12:01:00Z','passed')`)
	archiveTestOK(t, err)
	archiveTestOK(t, f.logs.Append(t.Context(), f.run.ID, []byte(strings.Repeat("x", 512))))
	newer := retainedPassedRun(t, f, "newer", 16)
	f.logs.BindRetention(48, f.db.LogRetentionCandidates)
	archiveTestOK(t, f.logs.EnforceRetention(t.Context()))
	protected, err := f.logs.Usage(t.Context(), f.run.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	eligible, err := f.logs.Usage(t.Context(), newer.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	if protected.Trimmed || protected.Body.Logical < 512 || !eligible.Trimmed || eligible.Body.Logical != 0 {
		t.Fatal("protected bodies did not contribute pressure or lost protection", protected, eligible)
	}
	preview, err := f.logs.Inventory(t.Context(), purgeStoreOptions().Clock)
	archiveTestOK(t, err)
	if preview.Body.Logical <= preview.BudgetBytes || preview.Evictions != 1 {
		t.Fatal("unreclaimable pressure was hidden", preview)
	}
}

func retainedPassedRun(t *testing.T, f purgeComposition, id string, size int) stateport.Run {
	t.Helper()
	input := purgeReacceptance(t, f.input, id)
	r, err := purgeAccept(t.Context(), f.db, input)
	if err != nil {
		t.Fatal("accept passed-run fixture", err)
	}
	binding := purgeRunBinding(r)
	binding.Workflow.UID, binding.Workflow.Name = id+"-uid", id+"-workflow"
	if err := f.db.BindWorkflow(t.Context(), stateport.Action{Actor: "operator"}, binding); err != nil {
		t.Fatal("bind passed-run fixture", err)
	}
	r, err = f.db.Run(t.Context(), r.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, f.logs.Append(t.Context(), r.ID, []byte(strings.Repeat("p", size))))
	archiveTestOK(t, f.db.Finish(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	archiveTestOK(t, f.logs.CompleteArchive(t.Context(), r.ID, binding.Workflow.UID, false))
	r, err = f.db.Run(t.Context(), r.ID)
	archiveTestOK(t, err)
	return r
}

func retainedPromotion(r stateport.Run) model.Promotion {
	return model.Promotion{ID: "promote-" + r.ID, Repo: r.Repo, SourceRunID: r.ID, SourceSHA: r.ObjectSHA, ResultSHA: r.ObjectSHA, Actor: "operator", Caller: actor.Actor{Identity: "operator"}}
}

func TestRetentionBodyBudgetTrimsOldestWithPromotionReason(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	newer := retainedPassedRun(t, f, "newer", 16)
	f.logs.BindRetention(16, f.db.LogRetentionCandidates)
	archiveTestOK(t, f.logs.EnforceRetention(t.Context()))
	oldUsage, err := f.logs.Usage(t.Context(), f.run.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	newUsage, err := f.logs.Usage(t.Context(), newer.ID, purgeStoreOptions().Clock())
	archiveTestOK(t, err)
	if !oldUsage.Trimmed || oldUsage.Body.Logical != 0 || oldUsage.Index.Logical == 0 || newUsage.Trimmed || newUsage.Body.Logical != 16 {
		t.Fatal("budget did not trim just the oldest body", oldUsage, newUsage)
	}
	head := purgeAuditHead(t, f.db.sql)
	err = f.db.PreparePromotion(t.Context(), stateport.Action{Actor: "operator"}, retainedPromotion(f.run))
	refusal := publicerr.Classify(err)
	if err == nil || refusal.Code() != publicerr.Conflict || refusal.Reason() != "log body trimmed by retention budget" || len(refusal.Remedy()) > 120 {
		t.Fatal("trimmed promotion has a misleading refusal", err)
	}
	if head != purgeAuditHead(t, f.db.sql) {
		t.Fatal("refused promotion mutated audit")
	}
	archiveTestOK(t, f.db.PreparePromotion(t.Context(), stateport.Action{Actor: "operator"}, retainedPromotion(newer)))
}

func TestStatusWarnsAtEightyPercentRetainedLogs(t *testing.T) {
	f, _ := archiveTransferFixture(t)
	c := f.o.c
	preview, err := c.logs.Inventory(t.Context(), c.clock.Now)
	archiveTestOK(t, err)
	// Adjacent byte budgets straddle the inclusive 80% threshold.
	budget := preview.RetainedBytes * 5 / 4
	for _, tc := range []struct {
		budget int64
		want   string
	}{{budget + 1, "none"}, {budget, "Retained logs at 80% of budget or more."}, {budget - 1, "Retained logs at 80% of budget or more."}} {
		c.logs.BindRetention(tc.budget, c.store.LogRetentionCandidates)
		rows := settingsRows{}
		rows.logRetention(t.Context(), serverAdministration{f.o})
		// Decode the public status payload before asserting its CLI rendering.
		raw, err := json.Marshal(apicontract.SystemStatus{Settings: &rows.values})
		archiveTestOK(t, err)
		var status apicontract.SystemStatus
		archiveTestOK(t, json.Unmarshal(raw, &status))
		found := false
		for _, row := range *status.Settings {
			if row.Name == "log retention warning" {
				found = true
				if row.Value != tc.want {
					t.Fatalf("budget %d: warning %q, want %q", tc.budget, row.Value, tc.want)
				}
			}
		}
		if !found {
			t.Fatal("status omitted retention warning")
		}
		assertSettingsCLI(t, raw, *status.Settings)
	}
}

func TestRetentionProtectionAfterSnapshotStillContributesPressure(t *testing.T) {
	t.Parallel()
	for _, protectAfterSnapshot := range []bool{false, true} {
		t.Run(fmt.Sprint(protectAfterSnapshot), func(t *testing.T) {
			f := newPurgeComposition(t, false, false, false)
			newer := retainedPassedRun(t, f, "newer", 16)
			protect := func() {
				archiveTestOK(t, f.db.PreparePromotion(t.Context(), stateport.Action{Actor: "operator"}, retainedPromotion(f.run)))
			}
			if !protectAfterSnapshot {
				protect()
			}
			f.logs.BindRetention(16, func(ctx context.Context) ([]string, error) {
				ids, err := f.db.LogRetentionCandidates(ctx)
				if protectAfterSnapshot {
					protect()
					protectAfterSnapshot = false
				}
				return ids, err
			})
			trimErr := f.logs.EnforceRetention(t.Context())
			protected, err := f.logs.Usage(t.Context(), f.run.ID, purgeStoreOptions().Clock())
			archiveTestOK(t, err)
			if protected.Trimmed || protected.Body.Logical == 0 {
				t.Fatal("protection fence lost body", protected, trimErr)
			}
			current, err := f.db.LogRetentionCandidates(t.Context())
			archiveTestOK(t, err)
			usage, err := f.logs.Usage(t.Context(), newer.ID, purgeStoreOptions().Clock())
			archiveTestOK(t, err)
			promotionErr := f.db.PreparePromotion(t.Context(), stateport.Action{Actor: "operator"}, retainedPromotion(newer))
			if !usage.Trimmed || usage.Body.Logical != 0 || promotionErr == nil {
				t.Fatalf("protected pressure did not trim eligible body: trimmed=%v body=%d current=%v trim=%v promotion=%v", usage.Trimmed, usage.Body.Logical, current, trimErr, promotionErr)
			}
		})
	}
}
