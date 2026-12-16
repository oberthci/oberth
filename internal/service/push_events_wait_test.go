package service_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPushEventsWaitOwnScope(t *testing.T) {
	for _, task := range []bool{false, true} {
		for _, snapshot := range []bool{false, true} {
			t.Run(fmt.Sprint(task, snapshot), func(t *testing.T) {
				checkPushEventsWaitOwnScope(t, task, snapshot)
			})
		}
	}
}

func checkPushEventsWaitOwnScope(t *testing.T, task, snapshot bool) {
	t.Helper()
	f, db, _, h := realNoticeFixture(t)
	who := workerCaller()
	who.Actor.Scope = []string{":push", repository}
	f.store.Actors[who.Actor.Fingerprint] = who.Actor
	// A second run in the very same repository belongs to another identity.
	b := batch(t)
	b.ReceiveID, b.Actor.Identity = "foreign-receive", "another-pusher"
	b.Runs[0].Request.ReceiveID, b.Runs[0].Request.Actor = b.ReceiveID, b.Actor
	b.Runs[0].Prepared = landedAdmission(t, "abcdef02000000000000000000000002", b.Runs[0].Request)
	b.Runs[0].Actions, b.Runs[0].Events = nil, nil
	if _, err := db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	writes := []stateport.EventWrite{
		{Event: model.AgentEvent{Kind: "run.held", Repo: repository, RunID: "abcdef02000000000000000000000002", At: at()}, Dedupe: "foreign-hold"},
		{Event: model.AgentEvent{Kind: "issue.updated", Repo: repository, RunID: runID, At: at()}, Dedupe: "issue-fact"},
		{Event: model.AgentEvent{Kind: "run.updated", Repo: repository, RunID: runID, At: at()}, Dedupe: "updated-fact"},
		{Event: model.AgentEvent{Kind: "run.finished", Repo: repository, RunID: "unknown-run", At: at()}, Dedupe: "unknown-run"},
	}
	if err := db.RecordEvents(t.Context(), writes); err != nil {
		t.Fatal(err)
	}
	q := apicontract.EventsWaitArgs{Own: true, Snapshot: snapshot, AfterID: new(int64(0))}
	var result apicontract.EventResult
	if task {
		raw, _ := json.Marshal(q)
		v, err := f.s.CreateTask(t.Context(), who, "events_wait", raw)
		if err != nil {
			t.Fatal(err)
		}
		v, err = f.s.ReadTask(t.Context(), who, v.TaskID, false)
		if err != nil {
			t.Fatal(err)
		}
		result = observationPayload[apicontract.EventResult](t, v)
	} else {
		call, err := f.s.PrepareEventsWait(t.Context(), who, q)
		result, err = execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(result.Events) != 1 || result.Events[0].RunID != runID || result.Events[0].Kind != "run.held" {
		t.Fatal("push events leaked another run or kind", result)
	}
}

func TestPushEventsWaitRefusesWiderFilters(t *testing.T) {
	for _, q := range []apicontract.EventsWaitArgs{{}, {Own: false, Snapshot: true}, {Own: true, Kinds: []string{"issue.updated"}}, {Own: true, Kinds: []string{"run.held", "run.updated"}}} {
		for _, task := range []bool{false, true} {
			f, _, _, _ := realNoticeFixture(t)
			who := workerCaller()
			who.Actor.Scope = []string{":push", repository}
			f.store.Actors[who.Actor.Fingerprint] = who.Actor
			var err error
			if task {
				raw, _ := json.Marshal(q)
				_, err = f.s.CreateTask(t.Context(), who, "events_wait", raw)
			} else {
				_, err = f.s.PrepareEventsWait(t.Context(), who, q)
			}
			requireCode(t, err, publicerr.Forbidden)
			if got := publicerr.Classify(err).Remedy(); got != "Use events_wait with own:true and CI fact kinds, or run_wait for your run." {
				t.Fatal("missing allowed alternative", got)
			}
		}
	}
}
