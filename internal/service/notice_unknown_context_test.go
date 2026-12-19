package service_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestRunNoticeUnknownSnapshotStep(t *testing.T) {
	for _, tc := range []struct{ name, node, step, want string }{
		{"long", "native-node", "integration-validation-for-supported-platforms.distribution-packaging-for-release-candidates.check-container-artifacts-and-runtime-contracts", "integration-validation-for-supported-platforms.distribution-packaging-for-release-candidates.check-container-artifacts-and-runtime-contracts"},
		{"nested", "native-node", "[2].unit", "[2].unit"},
		{"root", "native-node", "", "build"},
		{"run-only", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: tc.step, Name: "build", HoldArmed: true}}
			f.store.native.SeedRun(r)
			h := fixtureHold(runID)
			h.NodeID, h.Step, h.AvailabilityUnknown = tc.node, tc.step, true
			f.holds.setLive(runID, []model.LiveHold{h})
			page := readOpenHoldSnapshot(t, f, apicontract.EventsWaitArgs{Own: true, Snapshot: true})
			if len(page.OpenHolds) != 1 {
				t.Fatal(page)
			}
			e := page.OpenHolds[0]
			assertUnknownNoticeContext(t, e, tc.want)
		})
	}
}

func assertUnknownNoticeContext(t *testing.T, e model.AgentEvent, step string) {
	t.Helper()
	var got model.LiveHold
	if err := json.Unmarshal(e.Data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Step != step || e.Repo != repository || e.Ref != "refs/heads/topic" {
		t.Fatal("unknown snapshot lost known context", e, got)
	}
	if !got.AvailabilityUnknown || got.Actionable || got.Generation != 0 || got.PodUID != "" || e.NextCommand == nil || e.NextCommand.Name != "run_get" {
		t.Fatal("unknown snapshot granted hold authority", e, got)
	}
}
