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

func TestHeldWaitTextNamesEndAndOffersHoldBesideIt(t *testing.T) {
	who := []model.HoldParticipant{{Label: "lane", Host: "box"}}
	ended := model.HeldNotice{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1}
	live := ended
	live.Generation, live.SecondsAfterOpen, live.FirstCommand = 2, 600, nextFixture("oberth log deadbeef build")
	live.OpenBy = time.Date(2030, 1, 1, 0, 10, 0, 0, time.UTC)
	for _, c := range []struct {
		end     model.HoldEnd
		notices []model.HeldNotice
		lists   int
		want    []string
		absent  string
	}{
		{model.HoldEnd{HeldNotice: ended, Outcome: "resumed", Participants: who}, []model.HeldNotice{live}, 1, []string{
			"Hold ended build: resumed; lane@box\n", "Held build: open_by ", "--pod-uid pod --hold-generation 2\n",
			`--after-holds '["node:pod:2"]' --hold-end-cursor 43`,
		}, "node:pod:1"},
		{model.HoldEnd{HeldNotice: ended, Outcome: "released", Category: "outside-container", Reason: "needs a new base image", Participants: who}, nil, 0, []string{
			"Hold ended build: released, outside-container: needs a new base image; lane@box\n", `--after-holds '[]' --hold-end-cursor 43`,
		}, "Held build"},
		{model.HoldEnd{HeldNotice: ended, Outcome: "failed", Reason: stepmodel.HoldLossPodGone, ExitCode: new(7)}, nil, 0, []string{
			"Hold ended build: failed: hold lost: pod gone; command exited with code 7\n", `--after-holds '[]' --hold-end-cursor 43`,
		}, "Held build"},
	} {
		b := fake.Bindings()
		result := apicontract.WaitResult{HoldEndCursor: 43, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, HeldNotices: c.notices, HoldEnds: []model.HoldEnd{c.end}}
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: result}
		listed := live
		listed.Actionable = true
		list := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: listed, State: "held", PodName: "pod-name"}}}}
		b.RunHoldList.Handler = list
		app, out, diagnostic := fixture(t, b)
		if code := app.run(t.Context(), []string{"run", "wait", "deadbeef", "--until", "held", "--after-holds", `["node:pod:1"]`, "--hold-end-cursor", "40"}); code != 0 {
			t.Fatal(code, diagnostic.String())
		}
		if calls, _, _ := list.Observed(); len(calls) != c.lists {
			t.Fatal("hold listing calls", len(calls), c.end.Outcome)
		}
		for _, text := range c.want {
			if !strings.Contains(out.String(), text) {
				t.Fatal("missing "+text, out.String())
			}
		}
		if strings.Contains(out.String(), c.absent) {
			t.Fatal("unexpected "+c.absent, out.String())
		}
	}
}

func TestHoldRecordEndTextHasFirstActionTimes(t *testing.T) {
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	var out strings.Builder
	end := model.HoldEnd{HeldNotice: model.HeldNotice{Step: "build"}, Outcome: "expired", Reason: "native deadline", Participants: []model.HoldParticipant{{Label: "lane", Actions: map[string]time.Time{"looked": at, "exec": at.Add(time.Minute)}}}}
	if err := renderHoldEnds(&out, []model.HoldEnd{end}); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"expired: native deadline", "lane looked 2030-01-01T00:00:00Z", "exec 2030-01-01T00:01:00Z"} {
		if !strings.Contains(out.String(), text) {
			t.Fatal(out.String())
		}
	}
}
