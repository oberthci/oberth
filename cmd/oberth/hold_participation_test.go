package main

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldParticipationCLIAndClaim(t *testing.T) {
	for _, reason := range []string{"held; no agent waiting", "held; agent waiting", "told lane 1 min ago", "lane is on it, last action 1 min ago", "lane session ended", ""} {
		t.Run(reason, func(t *testing.T) {
			checkHoldParticipationCLI(t, reason)
		})
	}
}

func TestHoldCLIPrintsStructuredTimesWithZone(t *testing.T) {
	zone := time.FixedZone("local", 3600)
	start := time.Date(2026, 1, 1, 13, 0, 0, 0, zone)
	end, sessionEnd := start.Add(20*time.Minute), start.Add(time.Minute)
	hold := model.LiveHold{
		HeldNotice: model.HeldNotice{Step: "build", Generation: 2, HeldSince: start, OfferedAt: start.Add(10 * time.Minute)},
		HoldReason: "lane session ended", End: end,
		Participants: []model.HoldParticipant{{Label: "lane", EndedAt: &sessionEnd}},
	}
	for _, args := range [][]string{{"run", "get", "12345678"}, {"run", "hold", "list", "12345678"}} {
		b := fake.Bindings()
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{
			RunSummary: stepmodel.RunSummary{ID: "12345678", Steps: []stepmodel.RunStep{{Path: "build", Status: stepmodel.StepHeld, HoldReason: hold.HoldReason}}},
			Holds:      []model.LiveHold{hold},
		}}
		b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{hold}}}
		app, out, diagnostic := fixture(t, b)
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(args, code, diagnostic.String())
		}
		for _, at := range []time.Time{start, hold.OfferedAt, end, sessionEnd} {
			if !strings.Contains(out.String(), at.Format(time.RFC3339)) {
				t.Fatal(args, "missing zone-bearing time", at, out.String())
			}
		}
	}
}

func TestHoldClaimCLI(t *testing.T) {
	end := time.Date(2026, 1, 1, 12, 20, 0, 0, time.UTC)
	b := fake.Bindings()
	h := &fake.Handler[apicontract.RunHoldClaimArgs, apicontract.RunHoldClaimResult]{Value: apicontract.RunHoldClaimResult{End: end}}
	b.RunHoldClaim.Handler = h
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "hold", "claim", "12345678", "build", "--hold-generation", "1", "--expect-s", "120", "--note", "checking inputs"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	inputs, _, calls := h.Observed()
	if calls != 1 || inputs[0].ExpectS == nil || *inputs[0].ExpectS != 120 || inputs[0].Note != "checking inputs" || !strings.Contains(out.String(), end.Format(time.RFC3339)) {
		t.Fatal(inputs, calls, out.String())
	}
}

func checkHoldParticipationCLI(t *testing.T, reason string) {
	t.Helper()
	for _, surface := range []string{"get", "list"} {
		b := fake.Bindings()
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepHeld, DisplayReason: "held for a fix", HoldReason: reason}}}}}
		b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{Step: "build"}, HoldReason: reason}}}}
		app, out, diagnostic := fixture(t, b)
		args := []string{"run", "get", "12345678"}
		if surface == "list" {
			args = []string{"run", "hold", "list", "12345678"}
		}
		if code := app.run(t.Context(), args); code != 0 || reason != "" && !strings.Contains(out.String(), reason) {
			t.Fatal(code, out.String(), diagnostic.String())
		}
		if reason == "" && strings.Contains(out.String(), "lane") {
			t.Fatal("ended hold retained worker", out.String())
		}
	}
}
