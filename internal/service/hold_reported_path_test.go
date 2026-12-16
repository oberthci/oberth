package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/store"
)

func TestReportedBlockKeepsLongAdmittedPath(t *testing.T) {
	path := strings.Join([]string{
		"integration-validation-of-generated-release-artifacts",
		"platform-matrix-linux-amd64-and-arm64-cross-compilation",
		"container-image-runtime-startup-and-dependency-checks",
		"workflow-output-verification-before-package-publishing",
	}, ".")
	f, db := reportedPathFixture(t, path)
	h := fixtureHold(runID)
	h.Step, h.Actionable, h.Reason = path, false, "secret step follows"
	for range 2 {
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal("native block report rejected an admitted path", err)
		}
	}
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil || len(stats.Totals.Refusals) != 1 || stats.Totals.Refusals[0].Count != 1 {
		t.Fatal("native block was lost or counted twice", stats, err)
	}
	record, err := db.HoldRecord(t.Context(), stateport.HoldAction{RunID: runID, Step: path, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: "native-" + runID, Generation: h.Generation}})
	if err != nil || len(record.Refusals) != 1 || record.Refusals[0].Step != path {
		t.Fatal("refusal lost the exact native path", record, err)
	}
}

func reportedPathFixture(t *testing.T, path string) (*fixture, *store.Store) {
	t.Helper()
	f := setup(t)
	db := landedStore(t, f)
	landedRepository(t, db)
	b := batch(t)
	b.Runs[0].Request.Assist = new(true)
	view := landedAdmission(t, runID, b.Runs[0].Request).View()
	view.Plan.Entries[0].Path = path
	prepared, err := admissioncontract.Seal(view)
	if err != nil {
		t.Fatal(err)
	}
	b.Runs[0].Prepared = prepared
	accepted, err := db.AcceptBatch(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	contracttest.BindCycleRun(t, db, accepted.Runs[0])
	useNoticeStore(t, f, db)
	return f, db
}
