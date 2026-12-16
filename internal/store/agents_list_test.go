package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAgentsOnlineRunStepAndScope(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	firstSeen := now
	s.options.Clock = func() time.Time { return now }
	a := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane", Host: "node"}}
	one, two := manualIssue(t, s), manualIssue(t, s)
	for _, v := range []model.Issue{one, two} {
		requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node", Vendor: "chatgpt"}}))
	}
	r, _ := accepted(t, s, "online-run")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor',?,'$.trigger','branch') WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", one.ID), a.Actor, r.ID)
	requireOK(t, err)
	at := now.Add(90 * time.Minute)
	steps := []stepmodel.RunStep{{Path: "verify", Name: "verify", Status: stepmodel.StepHeld, StartedAt: &at}}
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO native_steps VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET value=excluded.value`, r.ID, encode(steps))
	requireOK(t, err)
	now = now.Add(2 * time.Hour)
	before := independentHead(t, s.readers)
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "idle", Limit: 1})
	requireOK(t, err)
	online := model.OnlineAgents(page.LeaseAgents, true)
	if online.Count != 1 || len(online.Rows) != 1 {
		t.Fatal(online)
	}
	want := model.OnlineAgent{State: "gone", Agent: "lane", Host: "node", Vendor: "chatgpt", Issues: []int64{two.ID, one.ID}, LastSeen: at, RunID: r.ID, RunState: "held", Step: "verify"}
	if !reflect.DeepEqual(online.Rows, []model.OnlineAgent{want}) {
		t.Fatal(online)
	}
	// The linked run may keep a session alive across scopes, but disclose no run facts there.
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET revision=revision+1,upstream='private',repo='',value=json_set(value,'$.upstream','private','$.repo','') WHERE id=?`, two.ID)
	requireOK(t, err)
	page, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"private"}}, model.IssueFilter{Limit: 1})
	requireOK(t, err)
	online = model.OnlineAgents(page.LeaseAgents, true)
	want.Issues = []int64{two.ID}
	want.RunID, want.RunState, want.Step = "", "", ""
	want.LastSeen = firstSeen
	if online.Count != 1 || !reflect.DeepEqual(online.Rows, []model.OnlineAgent{want}) {
		t.Fatal("run details leaked", online)
	}

	if independentHead(t, s.readers) != before {
		t.Fatal("agent read wrote state")
	}
	checkAgentLockWire(t, page.Issues[0].Lock)

	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed' WHERE id=?`, r.ID)
	requireOK(t, err)
	page, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"private"}}, model.IssueFilter{Limit: 1})
	requireOK(t, err)
	if len(page.LeaseAgents) != 0 {
		t.Fatal("terminal run kept agent online", page.LeaseAgents)
	}
}

func checkAgentLockWire(t *testing.T, lock *model.IssueLock) {
	t.Helper()
	// The existing issue lock wire shape must not gain the roster-only observations.
	raw, err := json.Marshal(lock)
	requireOK(t, err)
	var fields map[string]any
	requireOK(t, json.Unmarshal(raw, &fields))
	for _, key := range []string{"RunStep", "RunActivity", "run_step", "run_activity"} {
		if _, ok := fields[key]; ok {
			t.Fatal(fields)
		}
	}
}
