package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeOpenedHoldNeverPickedUp(t *testing.T) {
	for _, outcome := range []string{"expired", "cancelled"} {
		t.Run(outcome, func(t *testing.T) { checkNativeOpenedHold(t, outcome) })
	}
}

func checkNativeOpenedHold(t *testing.T, outcome string) {
	t.Helper()
	p := defaultEvidenceAdmission(t)
	db := compositionStore(t)
	registerCompositionRepository(t, db, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	native := &nativefake.Workflows{}
	now := compositionClock()
	c := argojob.Config{Workflows: native, Runs: db, Progress: db, Now: func() time.Time { return now }}
	_, err = newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode(w.Name, "", wf.NodeRunning, now.Add(-time.Minute).Unix())
	n.Name, n.FinishedAt = w.Name, meta.Time{}
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 0)
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: p.View().RunID, NodeID: n.ID, PodUID: string(pod.UID), Generation: 1, HeldSince: now, SecondsAfterOpen: 1200}, PodName: pod.Name}
	cache := &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	c.Cache, c.Pods = cache, &nativefake.Pods{Object: pod, ExecFunc: func(_ context.Context, q argojob.ExecRequest) error {
		_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"held\",\"generation\":1,\"heldSince\":%q,\"ttl\":1200,\"remaining_ms\":1200000}\n", h.HeldSince.Format(time.RFC3339))
		return err
	}}
	svc := conditionalService(t, db, db)
	c.Reporter = &reportSpy{HoldResultFunc: svc.ObserveHold, HeldFunc: svc.Held, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	// No hold-list/get, pickup or agent exec is performed, even after reopening.
	if outcome == "cancelled" {
		r, err := db.Run(t.Context(), h.RunID)
		compositionOK(t, err)
		_, err = db.Cancel(t.Context(), stateport.Action{Actor: "operator", Reason: "new push"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		compositionOK(t, err)
	} else {
		now = now.Add(20 * time.Minute)
		n.Phase, n.FinishedAt, w.Status.Phase = wf.NodeFailed, meta.NewTime(now), wf.WorkflowFailed
		seedTerminalReceipt(t, &n, h, "expired")
		w.Status.Nodes[n.ID] = n
		e.ProcessForTest(t.Context(), w.Name)
	}
	r, err := db.Run(t.Context(), h.RunID)
	compositionOK(t, err)
	assertNativeOpenedStats(t, db, r, outcome)
	rows, _, err := db.Audit(t.Context(), 0, 100)
	compositionOK(t, err)
	opened, cancelled := false, false
	for _, row := range rows {
		if row.Action != "run.assist" {
			continue
		}
		var a struct {
			Kind       string
			HeldSince  time.Time
			TTLSeconds int64
			Cycle      *stateport.AssistCycleChange
		}
		compositionOK(t, json.Unmarshal([]byte(row.Details), &a))
		if a.Kind != "offer" || a.Cycle == nil {
			continue
		}
		if a.Cycle.Outcome == "" {
			opened = a.HeldSince.Equal(h.HeldSince) && a.TTLSeconds == 1200
		}
		if a.Cycle.Outcome == "canceled" {
			cancelled = row.Actor == "operator"
		}
	}
	if !opened || outcome == "cancelled" && !cancelled {
		t.Fatal("open/cancel receipt lost time, TTL or actor", opened, cancelled)
	}
}

func assertNativeOpenedStats(t *testing.T, db interface {
	AssistStats(context.Context, stateport.AssistStatsFilter) (model.AssistStats, error)
}, r stateport.Run, outcome string) {
	t.Helper()
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: compositionClock().Add(time.Hour)})
	compositionOK(t, err)
	raw, err := json.Marshal(stats.Totals)
	compositionOK(t, err)
	var counts struct {
		Offered   int                       `json:"holds_offered"`
		Picked    int                       `json:"holds_picked_up"`
		Unpicked  int                       `json:"holds_not_picked_up"`
		Cancelled int                       `json:"cancelled_while_held"`
		Reasons   []model.AssistReasonCount `json:"not_picked_up_reasons"`
	}
	compositionOK(t, json.Unmarshal(raw, &counts))
	wantReason := "expired"
	if outcome == "cancelled" {
		wantReason = "run cancelled"
	}
	wantCancelled := 0
	if outcome == "cancelled" {
		wantCancelled = 1
	}
	if !reflect.DeepEqual([]int{counts.Offered, counts.Picked, counts.Unpicked, counts.Cancelled}, []int{1, 0, 1, wantCancelled}) || !reflect.DeepEqual(counts.Reasons, []model.AssistReasonCount{{Reason: wantReason, Count: 1}}) {
		t.Fatal("opened hold missing from offered/unpicked outcomes", string(raw))
	}

	if len(r.Assistance.Cycles) != 0 || r.Assistance.Count != 0 || r.Origin.Assisted || stats.Totals.Resumes != 0 || stats.Totals.ExecSessions != 0 {
		t.Fatal("passive hold became intervention", r.Assistance, stats.Totals)
	}
}
