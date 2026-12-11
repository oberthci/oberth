package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldMessageFlagMatchesEveryList(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Status = stepmodel.RunFailed
	now := at()
	r.FinishedAt = &now
	f.store.native.SeedRun(r)
	for _, held := range []bool{true, false} {
		if !held {
			f.holds.setLive(runID, nil)
		}
		for _, q := range []apicontract.RunListArgs{{View: "held"}, {View: "all"}, {Status: "failed"}} {
			assertHeldMessageFlag(t, f, q, held)
		}
	}
}

func assertHeldMessageFlag(t *testing.T, f *fixture, q apicontract.RunListArgs, held bool) {
	t.Helper()
	call, err := f.s.Service.PrepareRunList(t.Context(), workerCaller(), q)
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if q.View == "held" && !held {
		if len(page.Runs) != 0 {
			t.Fatal(page)
		}
		return
	}
	if len(page.Runs) != 1 {
		t.Fatal(q, page)
	}
	raw, _ := json.Marshal(page.Runs[0])
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if (wire["held"] == true) != held {
		t.Fatalf("view=%q status=%q held=%v: %s", q.View, q.Status, held, raw)
	}
}
