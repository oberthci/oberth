package client

import (
	"encoding/json"
	"maps"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelSkipsRecordedResume(t *testing.T) {
	b := snapshotJournalBridge(t, false)
	e := lateHoldEvent("generation")
	var h model.HeldNotice
	if err := json.Unmarshal(e.Data, &h); err != nil {
		t.Fatal(err)
	}
	h.Actionable, h.Reason = false, model.HoldResumeRecordedReason
	e.Data, _ = json.Marshal(h)
	if err := b.pushEvents(apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{e}, NextAfterID: e.ID}}); err != nil {
		t.Fatal(err)
	}
	if len(channelNotices(t, b)) != 0 || len(b.channelDisk.receipts) != 0 || b.channelDisk.cursor.EventID != e.ID {
		t.Fatal("an in-progress rerun was announced or its cursor did not advance", b.channelDisk)
	}
	if history := channelFact(e); history.Content == "" || history.Meta["reason"] != model.HoldResumeRecordedReason {
		t.Fatal("catch-up lost the original hold fact and its current status", history)
	}
}

// The notice of a hold holds what the claim and the first command need.
func TestChannelHeldNoticeCarriesTheClaim(t *testing.T) {
	for name, tc := range map[string]struct{ data, next string }{
		"open":      {`"actionable":true`, `run_hold_claim {"hold_generation":1,"id":"invented-run","pod_uid":"pod-1","step":"check"}`},
		"blocked":   {`"actionable":false,"reason":"secret step follows"`, `run_hold_list {"id":"invented-run"}`},
		"unknown":   {`"availability_unknown":true`, `run_get {"id":"invented-run"}`},
		"not ready": {`"actionable":false`, `run_hold_list {"id":"invented-run"}`},
	} {
		data := json.RawMessage(`{"step":"check","node_id":"node","pod_uid":"pod-1","hold_generation":1,` + tc.data + `}`)
		fact := channelFact(model.AgentEvent{ID: 7, Kind: "run.held", RunID: "invented-run", Data: data})
		if fact.Meta["next_command"] != tc.next || fact.Meta["step"] != "check" || fact.Meta["hold_generation"] != "1" || fact.Meta["pod_uid"] != "pod-1" || fact.Meta["result"] != "" {
			t.Error(name, fact)
		}
	}
}

func TestChannelHoldEndNamesStepAndResult(t *testing.T) {
	for _, tc := range []struct{ data, content, result, reason string }{
		{`"result":"resumed, passed"`, "Run invented-run step check passed after the resume; event 9", "resumed, passed", ""},
		{`"result":"resumed, failed"`, "Run invented-run step check failed after the resume; event 9", "resumed, failed", ""},
		{`"result":"resumed"`, "Run invented-run step check resumed, result unknown; event 9", "resumed", ""},
		{`"result":"released"`, "Run invented-run step check hold released; event 9", "released", ""},
		{`"result":"expired"`, "Run invented-run step check hold expired; event 9", "expired", ""},
		{`"result":"cancelled"`, "Run invented-run step check hold cancelled; event 9", "cancelled", ""},
		{`"result":"failed","reason":"hold lost: pod gone"`, "Run invented-run step check hold lost; event 9", "failed", "hold lost: pod gone"},
		{`"result":"failed","reason":"authored text"`, "Run invented-run step check hold lost; event 9", "failed", ""},
		{`"result":"execute imaginary-command"`, "Run invented-run step check hold ended; event 9", "", ""},
		{`"result":"abandoned"`, "Run invented-run step check hold ended; event 9", "", ""},
		{`"result":"resumed, failed","held_again":true`, "", "", ""},
	} {
		data := json.RawMessage(`{"step":"check","node_id":"node","pod_uid":"pod-1","hold_generation":2,` + tc.data + `}`)
		fact := channelFact(model.AgentEvent{ID: 9, Kind: "run.hold_ended", RunID: "invented-run", Data: data})
		if fact.Content != tc.content || fact.Meta["result"] != tc.result || fact.Meta["reason"] != tc.reason {
			t.Error(tc.data, fact)
		}
		if fact.Content != "" && (fact.Meta["hold_generation"] != "2" || fact.Meta["pod_uid"] != "pod-1" || fact.Meta["next_command"] != `run_get {"id":"invented-run"}`) {
			t.Error("identity or next command missing", fact.Meta)
		}
	}
}

// One notice says both: the resumed command failed, and the step waits again.
func TestChannelHeldAgainSaysTheResult(t *testing.T) {
	data := json.RawMessage(`{"step":"check","node_id":"node","pod_uid":"pod-1","hold_generation":2,"actionable":true}`)
	fact := channelFact(model.AgentEvent{ID: 9, Kind: "run.held", RunID: "invented-run", Data: data})
	want := map[string]string{"run": "invented-run", "step": "check", "repo": "", "ref": "", "kind": "run.held", "event_id": "9", "hold_generation": "2", "pod_uid": "pod-1", "result": "resumed, failed",
		"reply_tool": "channel_reply", "next_command": `run_hold_claim {"hold_generation":2,"id":"invented-run","pod_uid":"pod-1","step":"check"}`}
	if fact.Content != "Run invented-run step check failed after the resume and is held again; event 9" || !maps.Equal(fact.Meta, want) {
		t.Fatal(fact)
	}
}

func TestChannelNeedsThePodBeforeSuggestingAClaim(t *testing.T) {
	for _, pod := range []string{"", "unknown pod"} {
		data, _ := json.Marshal(model.HeldNotice{Step: "build", Generation: 1, PodUID: pod, Actionable: true})
		fact := channelFact(model.AgentEvent{ID: 5, RunID: "invented-run", Kind: "run.held", Data: data})
		if fact.Meta["next_command"] != `run_hold_list {"id":"invented-run"}` {
			t.Fatal(fact)
		}
	}
}
