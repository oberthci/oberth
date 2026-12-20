package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWaitHoldNoticesFilterWireRows(t *testing.T) {
	for _, mode := range []string{"usable", "refused", "starting", "finishing", "unknown", "unarmed", "failed", "disappeared", "other run", "no generation", "no pod", "no node"} {
		t.Run(mode, func(t *testing.T) {
			rows := waitFilterRows(mode)
			wire, _ := json.Marshal(apicontract.HoldPage{Holds: rows})
			var page apicontract.HoldPage
			if err := json.Unmarshal(wire, &page); err != nil {
				t.Fatal(err)
			}
			notices := waitHoldNotices("run", page.Holds, nil)
			eligible := mode == "usable" || mode == "refused"
			if (len(notices) == 1) != eligible {
				t.Fatal("wrong wire notice eligibility", mode, notices)
			}
			notices = waitHoldNotices("run", page.Holds, []string{"node:uid:1"})
			if len(notices) != 0 {
				t.Fatal("known notice repeated", mode, notices)
			}
		})
	}
}

func waitFilterRows(mode string) []model.LiveHold {
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", NodeID: "node", PodUID: "uid", Generation: 1, Actionable: true}, PodName: "pod"}
	switch mode {
	case "refused":
		h.Actionable, h.Reason = false, "native deadline too soon"
	case "starting":
		h.Actionable, h.Reason = false, "starting"
	case "finishing":
		h.Actionable, h.Reason = false, "run is still finishing"
	case "unknown":
		h.AvailabilityUnknown = true
	case "unarmed", "failed":
		h = model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", Step: "build", Reason: "held step cannot resume"}}
	case "other run":
		h.RunID = "other"
	case "no generation":
		h.Generation = 0
	case "no pod":
		h.PodName = ""
	case "no node":
		h.NodeID = ""
	}
	rows := []model.LiveHold{h}
	if mode == "disappeared" {
		rows = nil
	}

	return rows
}

func TestWaitResumeAdviceUsesListedReadiness(t *testing.T) {
	a, out, _ := fixture(t, fake.Bindings())
	usable := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", Step: "build", NodeID: "node", PodUID: "uid", Generation: 1, Actionable: true}, PodName: "pod"}
	refused := usable
	refused.Step, refused.NodeID, refused.Actionable, refused.Reason = "test", "other", false, "native deadline too soon"
	result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning}, HeldNotices: []model.HeldNotice{usable.HeldNotice, refused.HeldNotice}}
	result.HeldNotices = waitHoldNotices("run", []model.LiveHold{usable, refused}, nil)
	wire, _ := json.Marshal(result)
	if err := a.nextHoldCommand(wire, true, nil, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "next: oberth run resume ") != 1 || !strings.Contains(out.String(), "--step build") || strings.Contains(out.String(), "--step test") || !strings.Contains(out.String(), waitHoldKey(refused.HeldNotice)) {
		t.Fatal("resume advice disagrees with current listed hold", out.String())
	}
	// A formerly usable hold may be refused by the current list read.
	out.Reset()
	usable.Actionable, usable.Reason = false, "pipeline changed"
	result.HeldNotices = waitHoldNotices("run", []model.LiveHold{usable, refused}, nil)
	wire, _ = json.Marshal(result)
	if err := a.nextHoldCommand(wire, true, nil, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "run resume") {
		t.Fatal("stale run snapshot offered resume", out.String())
	}
}

func TestWaitSkipsHoldWhoseResumeRuns(t *testing.T) {
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", NodeID: "node", PodUID: "uid", Generation: 1, Reason: model.HoldResumeRecordedReason}, PodName: "pod"}
	if waitHoldNotices("run", []model.LiveHold{h}, nil) != nil || waitHoldRefusals("run", []model.LiveHold{h}, nil) != nil {
		t.Fatal("wait returned a hold under repair")
	}
}

func TestWaitKnownRefusalWithNewHold(t *testing.T) {
	a, out, _ := fixture(t, fake.Bindings())
	previous := []string{"old:uid:1"}
	old := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "run", NodeID: "old", PodUID: "uid", Generation: 1, Reason: "native deadline too soon"}, PodName: "pod"}
	next := old
	next.NodeID, next.Actionable, next.Reason = "next", true, ""
	holds := []model.LiveHold{old, next}
	notices := waitHoldNotices("run", holds, previous)
	if len(notices) != 1 || notices[0].NodeID != "next" {
		t.Fatal("known refusal repeated alongside new hold", notices)
	}
	result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "run", Status: stepmodel.RunRunning}, HeldNotices: notices}
	wire, _ := json.Marshal(result)
	if err := a.nextHoldCommand(wire, true, previous, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `--after-holds '["old:uid:1","next:uid:1"]'`) {
		t.Fatal("continuation forgot previous identity", out.String())
	}
	if strings.Count(out.String(), "next: oberth run resume ") != 1 {
		t.Fatal("wrong resume advice", out.String())
	}
}

func TestWaitRefusalsRetainEveryReportedReason(t *testing.T) {
	first := waitFilterRows("refused")[0]
	first.Detail = "Only 1 s remain before the native deadline."
	second := first
	second.NodeID, second.Reason, second.Detail = "second", "pipeline changed", "live spec differs: spec.entrypoint"
	usable := first
	usable.NodeID, usable.Actionable, usable.Reason = "usable", true, ""
	pending := first
	pending.NodeID, pending.Reason = "pending", "starting"
	unknown := first
	unknown.NodeID, unknown.AvailabilityUnknown = "unknown", true
	rows := []model.LiveHold{first, second, usable, pending, unknown}
	for _, previous := range [][]string{nil, {waitHoldKey(first.HeldNotice)}} {
		refs := waitHoldRefusals("run", rows, previous)
		want := []model.LiveHold{first, second}
		if previous != nil {
			want = want[1:]
		}
		if len(refs) != len(want) {
			t.Fatal("reported the wrong refusals", refs)
		}
		for i, h := range want {
			if !reflect.DeepEqual(refs[i].HeldNotice, h.HeldNotice) || refs[i].Reason != h.Reason || refs[i].Detail != h.Detail {
				t.Fatal("discarded listed refusal facts", refs[i], h)
			}
		}
	}
}
