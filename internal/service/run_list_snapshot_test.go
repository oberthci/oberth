package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type retriedRunList struct {
	service.RunStore
	advance func()
}

func (r retriedRunList) ReadRunList(ctx context.Context, f stateport.RunListFilter, since *time.Time, held func(stateport.Run) bool) (stateport.RunListPage, error) {
	if _, err := r.RunStore.ReadRunList(ctx, f, since, held); err != nil {
		return stateport.RunListPage{}, err
	}
	r.advance()
	return r.RunStore.ReadRunList(ctx, f, since, held)
}

func TestRunListDiscardsHoldSnapshotOutsideRetriedWindow(t *testing.T) {
	f := heldFixture(t)
	f.c.Runs = retriedRunList{RunStore: f.store, advance: func() {
		r, err := f.store.native.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		r.Status, r.FinishedAt, r.Revision = stepmodel.RunPassed, new(at().Add(-48*time.Hour)), r.Revision+1
		f.store.native.SeedRun(r)
	}}
	f.restart(t)
	page, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Runs) != 1 || page.Counts.Views["held"] != 0 || page.Runs[0].Held || len(page.Runs[0].Holds) != 0 {
		t.Fatal("discarded generation leaked a live hold into an expired run", page)
	}
}
