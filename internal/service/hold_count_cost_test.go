package service_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type heldReadMeter struct {
	service.RunStore
	rows atomic.Int64
}

func (m *heldReadMeter) Runs(ctx context.Context, f stateport.RunFilter) ([]stateport.Run, error) {
	rows, err := m.RunStore.Runs(ctx, f)
	m.rows.Add(int64(len(rows)))
	return rows, err
}

type heldCountQuery struct {
	query       string
	total, held int
}

func TestHeldCountsDecodeOnlyEligibleRecentRuns(t *testing.T) {
	f := heldFixture(t)
	seedIneligibleHoldHistory(t, f)
	meter := &heldReadMeter{RunStore: f.c.Runs}
	f.c.Runs = meter
	f.restart(t)
	for _, tc := range []heldCountQuery{{"", 5002, 2}, {"needle", 1, 1}, {"no invented match", 0, 0}} {
		checkHeldCountCost(t, f, meter, tc)
	}
}

func checkHeldCountCost(t *testing.T, f *fixture, meter *heldReadMeter, tc heldCountQuery) {
	t.Helper()
	meter.rows.Store(0)
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Query: tc.query, ByRepo: true})
	counts, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if counts.Total == nil || *counts.Total != tc.total || counts.Views == nil {
		t.Fatalf("incomplete counts: %+v", counts)
	}
	held := 0
	for _, group := range (*counts.Views)["held"] {
		for _, n := range group.Counts {
			held += n
		}
	}
	if held != tc.held {
		t.Fatalf("query %q held=%d want=%d", tc.query, held, tc.held)
	}
	if rows := meter.rows.Load(); rows != int64(tc.held) {
		t.Fatalf("query %q decoded %d candidate rows, only %d can have live holds", tc.query, rows, tc.held)
	}
}

func seedIneligibleHoldHistory(t *testing.T, f *fixture) {
	t.Helper()
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5000; i++ {
		row := r.Clone()
		row.ID = fmt.Sprintf("%032x", i)
		row.Sequence = int64(i + 1)
		row.Status = stepmodel.RunPassed
		row.CreatedAt = at().Add(-time.Hour)
		row.FinishedAt = new(at().Add(-30 * time.Minute))
		row.Origin = model.RunOrigin{}
		switch i % 3 {
		case 0:
			row.Origin.AssistRequested = true
		case 1:
			row.Origin.WorkflowUID = "unarmed"
		case 2:
			row.Origin.AssistRequested = true
			row.Origin.ResumedFrom = "previous"
			row.Origin.WorkflowUID = "stale"
		}
		f.store.native.SeedRun(row)
	}
	r.ID = "ffffffffffffffffffffffffffffffff"
	r.Sequence = 5002
	r.Ref = "refs/heads/needle"
	r.Status = stepmodel.RunFailed
	r.FinishedAt = new(at().Add(-30 * time.Minute))
	r.Origin.ResumedFrom = "previous"
	r.Origin.ResumeUID = "resumed-native"
	r.Origin.WorkflowUID = ""
	f.store.native.SeedRun(r)
	f.holds.setLive(r.ID, []model.LiveHold{fixtureHold(r.ID)})
}
