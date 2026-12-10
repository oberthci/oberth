package service_test

import (
	"fmt"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestHeldCountsAreNotCappedAtRunPageLimit(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < stateport.RunPageLimit+3; i++ {
		row := r.Clone()
		row.ID = fmt.Sprintf("%032x", i)
		row.Sequence = 0
		f.store.native.SeedRun(row)
	}
	openFixtureCycle(t, f, runID)
	for i := 1; i < stateport.RunPageLimit+3; i++ {
		id := fmt.Sprintf("%032x", i)
		// Leave these holds unpicked: live membership must cross storage page boundaries.
		f.holds.setLive(id, []model.LiveHold{fixtureHold(id)})
	}
	call, err := f.s.Views().Counts.Handler.Prepare(t.Context(), workerCaller(), apicontract.UpstreamViewArgs{Held: true, ByRepo: true})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if got.Held == nil || *got.Held != stateport.RunPageLimit+3 || got.Repositories == nil || len(*got.Repositories) != 1 {
		t.Fatal(got)
	}
}
