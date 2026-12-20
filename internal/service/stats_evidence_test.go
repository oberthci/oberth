package service_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func selectedHoldStats(t *testing.T, f *fixture) apicontract.RunHoldStats {
	t.Helper()
	f.offset.Store(int64(3 * time.Minute))
	call, err := f.s.PrepareRunHoldStats(t.Context(), holdWorker(), apicontract.RunHoldStatsArgs{ID: runID, View: "full"})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.Holds) != 1 {
		t.Fatalf("stats err=%v rows=%d offered=%d", err, len(got.Holds), got.Totals.HoldsOffered)
	}
	return got
}

func TestAcknowledgedReleaseKeepsOutcomeAndParticipant(t *testing.T) {
	for _, claimed := range []bool{false, true} {
		f, _, h := observationHoldFixture(t)
		h.RemainingMS = 1200000
		f.holds.setLive(runID, []model.LiveHold{h})
		if err := f.s.ObserveHold(t.Context(), h); err != nil {
			t.Fatal(err)
		}
		c := holdWorker()
		if claimed {
			if _, err := claimHold(t, f, c, nil); err != nil {
				t.Fatal(err)
			}
		}
		c.Agent, c.ClientName = "releaser", "example-client"
		call, err := f.s.PrepareRunHoldRelease(t.Context(), c, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "needs-design"})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
		requireReleaseEvidence(t, selectedHoldStats(t, f), c, claimed)
	}
}

func requireReleaseEvidence(t *testing.T, got apicontract.RunHoldStats, c apicontract.Caller, claimed bool) {
	t.Helper()
	row := got.Holds[0]
	actions := slices.DeleteFunc(slices.Clone(row.Actions), func(a model.AssistStatsHoldAction) bool { return a.Action != "release" })
	if len(actions) != 1 {
		t.Fatal("expected one release action", row.Actions)
	}
	last := actions[0]
	if last.Agent != c.Agent || last.ClientName != c.ClientName || row.Cause != "released: needs design" || row.Outcome != stepmodel.HoldReleased ||
		got.Totals.ReleasedHolds != 1 || claimed == row.OpenedAt.IsZero() {
		t.Errorf("claimed=%t released=%d outcome=%q cause=%q action=%q agent=%q client=%q", claimed, got.Totals.ReleasedHolds, row.Outcome, row.Cause, last.Action, last.Agent, last.ClientName)
	}
}

func TestRefusedResumeAfterRefusedClaimCountsAttempt(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	c := holdWorker()
	claim, err := f.s.PrepareRunHoldClaim(t.Context(), c, apicontract.RunHoldClaimArgs{ID: runID, Step: h.Step, HoldGeneration: h.Generation + 1, Agent: "a"})
	if _, err = execute(t.Context(), claim, err); err == nil {
		t.Fatal("expected refused claim")
	}
	resume, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation + 1, Agent: "b"})
	if _, err = execute(t.Context(), resume, err); err == nil {
		t.Fatal("expected refused resume")
	}
	got := selectedHoldStats(t, f)
	assertRefusedResumeCount(t, f, got, "b")
}

func TestRepeatedRefusalPreservesSendingAgents(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	c := holdWorker()
	for _, agent := range []string{"a", "b", "b"} {
		resume, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Agent: agent, Commit: "1111111111111111111111111111111111111111"})
		if _, err = execute(t.Context(), resume, err); err == nil {
			t.Fatal("expected refused resume")
		}
	}
	got := selectedHoldStats(t, f)
	assertRefusedResumeCount(t, f, got, "a", "b")
}

func assertRefusedResumeCount(t *testing.T, f *fixture, got apicontract.RunHoldStats, agents ...string) {
	t.Helper()
	var senders, actions []string
	for _, agent := range got.Totals.Agents {
		if agent.PatchOrResumeTried != 1 {
			t.Fatal("a repeated submission changed the agent's hold count", agent)
		}
		senders = append(senders, agent.Agent)
	}
	for _, a := range got.Holds[0].Actions {
		if a.Action == "resume_refused" && a.Refused {
			actions = append(actions, a.Agent)
		}
	}
	call, err := f.s.PrepareRunGet(t.Context(), holdWorker(), apicontract.RunGetArgs{ID: runID, View: "full"})
	run, err := execute(t.Context(), call, err)
	slices.Sort(actions)
	if err != nil || run.HoldCounts == nil {
		t.Fatal("missing run_get hold counts", run.HoldCounts, err)
	}
	counts := [3]int{run.HoldCounts.PatchOrResume, got.Totals.HoldsWithPatchOrResume, got.Totals.RefusalCount}
	if counts != [3]int{1, 1, 1} {
		t.Fatal("wrong run detail, stats or public refusal count", counts)
	}
	if !slices.Equal(senders, agents) || !slices.Equal(actions, agents) {
		t.Fatalf("refusal fold lost or duplicated evidence: senders=%v actions=%v want=%v", senders, actions, agents)
	}
}

func readOwnHoldEvents(t *testing.T, f *fixture, who apicontract.Caller, q apicontract.EventsWaitArgs) apicontract.EventResult {
	t.Helper()
	call, err := f.s.PrepareEventsWait(t.Context(), who, q)
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestChannelHoldReceiptAfterGrantChange(t *testing.T) {
	f, db, _, h := realNoticeFixture(t)
	who := workerCaller()
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	old := heldEvent(t, db)
	later := publishLaterHold(t, f, db, h)
	who.Actor.Scope = []string{later.Repo}
	f.store.Actors[who.Actor.Fingerprint] = who.Actor
	q := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(old.ID),
		ChannelHoldReceipts: []apicontract.ChannelHoldReceipt{{ID: old.ID, RunID: old.RunID}}}
	for range 2 {
		got := readOwnHoldEvents(t, f, who, q)
		if !slices.ContainsFunc(got.Events, func(e model.AgentEvent) bool { return e.RunID == later.RunID && e.Kind == "run.held" }) {
			t.Fatal("stale receipt stopped the authorized journal page", got)
		}
	}
	c := stateport.HoldAction{RunID: h.RunID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{Generation: h.Generation}}
	people, err := db.HoldParticipants(t.Context(), c)
	if err != nil || len(people) != 0 {
		t.Fatal("stale receipt attributed an inaccessible hold", people, err)
	}
}

func publishLaterHold(t *testing.T, f *fixture, db *store.Store, h model.HeldNotice) model.AgentEvent {
	t.Helper()
	const repo, id = "origin/team/next", "1234567890abcdef1234567890abcdef"
	if _, err := db.RegisterRepository(t.Context(), stateport.Action{Actor: admin().Identity}, repo); err != nil {
		t.Fatal(err)
	}
	b := batch(t)
	b.Repository, b.ReceiveID = repo, "receive-next"
	run := &b.Runs[0]
	run.Request.Repo, run.Request.ReceiveID, run.Request.Assist = repo, b.ReceiveID, new(true)
	run.Prepared = landedAdmission(t, id, run.Request)
	run.Events = nil
	run.Actions[0].ResourceID = id
	if _, err := db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	h.RunID = id
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	return model.AgentEvent{RunID: id, Repo: repo}
}

func TestOwnWatchStoresChannelReceipt(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Held(t.Context(), h.HeldNotice); err != nil {
		t.Fatal(err)
	}
	e := heldEvent(t, db)
	who := workerCaller()
	who.Agent, who.ClientName = "watcher", "channel-client"
	who.ChannelWatch, who.HoldDelivery = true, "notice"
	if err := f.s.RecordHoldEventDelivery(t.Context(), who, []model.AgentEvent{e}, at()); err != nil {
		t.Fatal(err)
	}
	q := apicontract.EventsWaitArgs{Own: true, Snapshot: true, AfterID: new(e.ID),
		ChannelHoldReceipts: []apicontract.ChannelHoldReceipt{{ID: e.ID, RunID: e.RunID}}}
	readOwnHoldEvents(t, f, who, q)
	readOwnHoldEvents(t, f, who, q)
	got := selectedHoldStats(t, f)
	actions := slices.DeleteFunc(slices.Clone(got.Holds[0].Actions), func(a model.AssistStatsHoldAction) bool { return a.Delivery == "" })
	if got.Holds[0].Generation != h.Generation || len(actions) != 2 || !slices.ContainsFunc(actions, func(a model.AssistStatsHoldAction) bool { return a.Delivery == "notice" }) || !slices.ContainsFunc(actions, func(a model.AssistStatsHoldAction) bool { return a.Delivery == "channel" }) ||
		actions[0].ClientName != who.ClientName || actions[0].Agent != who.Agent {
		t.Fatal("own watch lost or duplicated the channel delivery", got.Holds)
	}
}

func TestWaitDeliveryCreditsDistinctClients(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	h.HeldSince = f.c.Now().Add(-time.Minute)
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	c := holdWorker()
	c.Agent, c.HoldDelivery, c.LeaseSession = "repair", "wait", ""
	for _, client := range []string{"client-one", "client-two", "client-two"} {
		c.ClientName = client
		if err := f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{h.HeldNotice}, f.c.Now()); err != nil {
			t.Fatal(err)
		}
	}
	got := selectedHoldStats(t, f)
	var clients []string
	for _, a := range got.Holds[0].Actions {
		if a.Delivery == "wait" {
			clients = append(clients, a.ClientName)
		}
	}
	if len(clients) != 2 {
		t.Errorf("successful wait writes by client-one,client-two,client-two: recorded clients=%v", clients)
	}
}

func TestHoldStatsRunWindowDefaultsToStart(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.CreatedAt = f.c.Now().Add(-3 * time.Hour)
	r.StartedAt = new(r.CreatedAt.Add(time.Hour))
	f.store.native.SeedRun(r)
	read := func(since, until time.Time) apicontract.RunHoldStats {
		args := apicontract.RunHoldStatsArgs{ID: r.ID, Until: until.Format(time.RFC3339Nano)}
		if !since.IsZero() {
			args.Since = since.Format(time.RFC3339Nano)
		}
		call, err := f.s.PrepareRunHoldStats(t.Context(), holdWorker(), args)
		stats, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}
	got := read(time.Time{}, r.StartedAt.Add(time.Minute))
	if !got.Since.Equal(*r.StartedAt) || got.Totals.WindowRunCount != 1 {
		t.Fatal("selected-run window starts at start", got.Since, got.Totals.WindowRunCount)
	}
	got = read(r.CreatedAt, r.StartedAt.Add(-time.Minute))
	if got.Totals.WindowRunCount != 0 {
		t.Fatal("included a run starting after the window", got.Totals.WindowRunCount)
	}
	got = read(r.CreatedAt.Add(time.Minute), r.StartedAt.Add(time.Minute))
	if got.Totals.WindowRunCount != 1 {
		t.Fatal("excluded a run starting inside the window", got.Totals.WindowRunCount)
	}
}

func TestHoldStatsReleaseBeforeOffer(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	heldAt := f.c.Now()
	h.HeldSince, h.RemainingMS = time.Time{}, 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	c := holdWorker()
	c.Agent, c.ClientName = "releaser", "release-client"
	call, err := f.s.PrepareRunHoldRelease(t.Context(), c, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "needs-design"})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	var wantOffered time.Time
	for _, observed := range []bool{false, true} {
		if observed {
			h.HeldSince, wantOffered = heldAt, heldAt
			if err := f.s.ObserveHold(t.Context(), h); err != nil {
				t.Fatal(err)
			}
		}
		got := selectedHoldStats(t, f)
		requireReleaseEvidence(t, got, c, false)
		run, err := f.s.PrepareRunGet(t.Context(), c, apicontract.RunGetArgs{ID: runID, View: "full"})
		result, err := execute(t.Context(), run, err)
		if err != nil || result.HoldCounts == nil || !reflect.DeepEqual(*result.HoldCounts, model.HoldCounts{Offered: 1, StepEnds: map[string]string{h.Step: stepmodel.HoldReleased}}) ||
			got.Totals.HoldsOffered != 1 || got.Totals.HoldsOpened != 0 || !got.Holds[0].OfferedAt.Equal(wantOffered) {
			t.Fatalf("observed=%t counts=%+v totals=%+v hold=%+v err=%v", observed, result.HoldCounts, got.Totals, got.Holds[0], err)
		}
	}
}

func TestHoldStatsReleaseRetryUsesAcknowledgmentIdentityAndTime(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("helper unavailable")
	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { return failed }
	c := holdWorker()
	c.Agent, c.ClientName = "first", "client-one"
	q := apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: "needs-design"}
	call, err := f.s.PrepareRunHoldRelease(t.Context(), c, q)
	if _, err = execute(t.Context(), call, err); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	pending := selectedHoldStats(t, f)
	if pending.Totals.ReleasedHolds != 0 || pending.Holds[0].Outcome == stepmodel.HoldReleased {
		t.Fatal("pending intent counted as a release", pending.Holds)
	}

	f.holds.Stop = func(context.Context, stateport.Run, model.LiveHold) error { return nil }
	retryAt := f.c.Now()
	c.Agent, c.ClientName = "second", "client-two"
	q.Category = "outside-container"
	call, err = f.s.PrepareRunHoldRelease(t.Context(), c, q)
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	got := selectedHoldStats(t, f)
	requireReleaseEvidence(t, got, c, false)
	for _, action := range got.Holds[0].Actions {
		if action.Action == "release" && !action.At.Equal(retryAt) {
			t.Errorf("release by %s/%s at %s, want %s", action.Agent, action.ClientName, action.At, retryAt)
		}
	}
}

func TestRefusedResumeKeepsClientsUnderSameAgentLabel(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	before, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	c := holdWorker()
	for _, name := range []string{"client-one", "client-two", "client-two"} {
		c.ClientName = name
		resume, err := f.s.PrepareRunResume(t.Context(), c, apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Agent: "same-agent", Commit: "1111111111111111111111111111111111111111"})
		if _, err = execute(t.Context(), resume, err); err == nil {
			t.Fatal("expected refused live commit")
		}
	}
	got := selectedHoldStats(t, f)
	var clients []string
	for _, action := range got.Holds[0].Actions {
		if action.Refused && action.Action == "resume_refused" {
			clients = append(clients, action.ClientName)
		}
	}
	slices.Sort(clients)
	after, err := db.Run(t.Context(), runID)
	counts := [2]int{got.Totals.RefusalCount, got.Totals.HoldsWithPatchOrResume}
	if err != nil || before.Revision != after.Revision ||
		!slices.Equal(clients, []string{"client-one", "client-two"}) || counts != [2]int{1, 1} {
		t.Fatalf("clients=%v public refusals=%d submitted holds=%d revision=%d to %d err=%v", clients, got.Totals.RefusalCount, got.Totals.HoldsWithPatchOrResume, before.Revision, after.Revision, err)
	}
}

func TestHoldStatsDeclaredFlakeFromAcceptedResume(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	h.RemainingMS = 1200000
	f.holds.setLive(runID, []model.LiveHold{h})
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
		_, err := acceptHeldDispatch(ctx, q)
		return err
	}
	f.offset.Store(int64(time.Minute))
	call, err := f.s.PrepareRunResume(t.Context(), holdWorker(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation, Flake: true})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	finishFixResumeCycle(t, f, h, "passed")
	got := selectedHoldStats(t, f)
	if got.Holds[0].Cause != "flake resumed" ||
		!slices.Equal(got.Totals.OutcomeCauses, []model.AssistReasonCount{{Reason: "flake resumed", Count: 1}}) {
		t.Fatalf("declared flake cause=%q totals=%v", got.Holds[0].Cause, got.Totals.OutcomeCauses)
	}
}
