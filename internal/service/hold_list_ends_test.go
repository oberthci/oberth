package service_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestHoldListEndedHistoryRealStore(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	// The immutable event journal is shared by the native hold-end producer and waits.
	end := model.HoldEnd{HeldNotice: h, Outcome: "released", At: at(), Category: "infra"}
	body, err := json.Marshal(end)
	if err != nil {
		t.Fatal(err)
	}
	event := stateport.EventWrite{Event: model.AgentEvent{Kind: string(model.EventRunHoldEnded), RunID: runID, Repo: repository, Data: body, At: at()}, Dedupe: "ended-fixture"}
	if err = db.RecordEvents(t.Context(), []stateport.EventWrite{event}); err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		HoldEnds []model.HoldEnd `json:"hold_ends"`
	}
	if err = json.Unmarshal(raw, &got); err != nil || len(got.HoldEnds) != 1 || got.HoldEnds[0].Outcome != "released" || got.HoldEnds[0].Generation != h.Generation {
		t.Fatal("hold list lost ended generation", string(raw), err)
	}
}

func TestHoldListEndedHistoryPagesRealStore(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	outcomes := []string{"released", "expired", "resumed"}
	events := make([]stateport.EventWrite, 35)
	for i := range events {
		h.Generation = int64(i + 1)
		body, err := json.Marshal(model.HoldEnd{HeldNotice: h, Outcome: outcomes[i%len(outcomes)], At: at()})
		if err != nil {
			t.Fatal(err)
		}
		events[i] = stateport.EventWrite{Event: model.AgentEvent{Kind: string(model.EventRunHoldEnded), RunID: runID, Repo: repository, Data: body, At: at()}, Dedupe: fmt.Sprintf("end-%d", i)}
	}
	if err := db.RecordEvents(t.Context(), events); err != nil {
		t.Fatal(err)
	}
	var cursor int64
	var all []model.HoldEnd
	for _, want := range []int{32, 3, 0} {
		call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID, HoldEndCursor: cursor})
		page, err := execute(t.Context(), call, err)
		if err != nil || page.HoldEndsUnavailable || len(page.HoldEnds) != want || len(page.Holds) != 0 || page.HoldEndCursor < cursor {
			t.Fatal("history page", page, err)
		}
		all = append(all, page.HoldEnds...)
		cursor = page.HoldEndCursor
	}
	checkEndedHistoryOrder(t, all, outcomes)
}

func checkEndedHistoryOrder(t *testing.T, all []model.HoldEnd, outcomes []string) {
	t.Helper()
	for i, end := range all {
		if end.Generation != int64(i+1) || end.Outcome != outcomes[i%len(outcomes)] {
			t.Fatal("history reordered", all)
		}
	}
}
