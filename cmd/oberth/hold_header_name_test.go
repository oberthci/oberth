package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
)

func TestActionableHoldHeaderDisplaysNameAndMatchesPath(t *testing.T) {
	for _, selectedPatchOnly := range []bool{false, true} {
		t.Run(fmt.Sprint(selectedPatchOnly), func(t *testing.T) {
			var out strings.Builder
			run := map[string]any{
				"assistance_header": map[string]any{"reason": "held", "step": "[0].verify", "step_name": "verify"},
				"holds": []any{
					map[string]any{"step": "verify", "patch_only": !selectedPatchOnly},
					map[string]any{"step": "[0].verify", "patch_only": selectedPatchOnly},
				},
			}
			if err := renderAssistFacts(&out, run, false); err != nil {
				t.Fatal(err)
			}
			want := "held · verify"
			if selectedPatchOnly {
				want += " · patches only"
			}
			if out.String() != want+"\n" {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
		})
	}
}

func TestRealStoreRestartKeepsNotReadyHold(t *testing.T) {
	f := newHeldStatusFixture(t)
	f.pickUp(t)
	call, err := f.svc.PrepareRunHoldList(t.Context(), f.caller(), apicontract.RunHoldListArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatal("confirmed hold missing", page, err)
	}
	if err := f.svc.Held(t.Context(), page.Holds[0].HeldNotice); err != nil {
		t.Fatal(err)
	}
	f.config.Pods.(*argofake.Pods).Object.Status.ContainerStatuses[0].Ready = false
	fresh := argojob.New(f.config)
	r, err := f.owner.c.store.Run(t.Context(), f.run.ID)
	if err != nil || len(r.Assistance.Cycles) != 1 {
		t.Fatal("durable hold cycle missing", r.Assistance, err)
	}
	rows, err := fresh.LiveHolds(t.Context(), r)
	if err != nil || len(rows) != 1 || !rows[0].AvailabilityUnknown || rows[0].PodUID != page.Holds[0].PodUID {
		t.Fatal("restart lost the not-ready hold", rows, err)
	}
}
