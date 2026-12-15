package main

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRunWaitRefusalContinuationGap(t *testing.T) {
	seed, pods, _ := newSiblingStatusFixture(t)
	pods.Object.Spec.ActiveDeadlineSeconds = new(int64(1))
	pods.Object.Status.StartTime = new(meta.NewTime(seed.owner.c.clock.Now().Add(-500 * time.Millisecond)))
	seed.observe(t)
	old := seed.observed
	rows, err := old.LiveHolds(t.Context(), seed.run)
	if err != nil || len(rows) != 1 || rows[0].Actionable || rows[0].Reason != "native deadline too soon" {
		t.Fatal("initial native refusal", rows, err)
	}
	previous, _ := json.Marshal([]string{waitHoldKey(rows[0].HeldNotice)})
	pods.other.Status.ContainerStatuses[0].Ready = true
	seed.config.Pods = &holdListReleasePods{siblingStatusPods: pods}
	observeReleaseSiblings(t, seed)
	ready := seed.observed
	rows, err = ready.LiveHolds(t.Context(), seed.run)
	if err != nil || len(rows) != 2 {
		t.Fatal("new native sibling hold missing", rows, err)
	}
	gap := refusalGap{seed: seed, ready: ready, rows: rows, previous: string(previous)}
	for _, stage := range []string{"before", "after"} {
		t.Run(stage, func(t *testing.T) {
			seed.publish(old)
			synctest.Test(t, func(t *testing.T) { gap.check(t, stage) })
		})
	}
}

type refusalGap struct {
	seed     *heldStatusFixture
	ready    *argojob.Executor
	rows     []model.LiveHold
	previous string
}

func (g refusalGap) check(t *testing.T, stage string) {
	t.Helper()
	f := frozenRefusalStatus(t, g.seed)
	calls := &refusalWaitCalls{}
	bindings := countedRefusalBindings(t, f, calls)
	handler := bindings.RunWait.Handler
	bindings.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(ctx context.Context, c apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		if calls.waits == 1 && stage == "before" {
			f.publish(g.ready)
		}
		return handler.Prepare(ctx, c, q)
	})
	app, out, diagnostic := fixtureCaller(t, bindings, refusalCaller(f))
	app.config.Now = refusalNow
	app.config.Wait = func(context.Context, time.Duration) error {
		t.Error("unexpected polling sleep")
		return context.Canceled
	}
	start := refusalNow()
	done := make(chan int, 1)
	go func() {
		done <- app.run(t.Context(), []string{"run", "wait", f.run.ID, "--until", "held", "--after-holds", g.previous, "--timeout-s", "3", "--json"})
	}()
	if stage == "after" {
		g.deliver(t, f, calls, done)
	}
	code := <-done
	var result apicontract.WaitResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err, out.String(), diagnostic.String())
	}
	elapsed := refusalNow().Sub(start)
	want := time.Duration(0)
	if stage == "after" {
		want = 500 * time.Millisecond
	}
	t.Logf("native sibling published %s continuation: code=%d elapsed=%s waits=%d timed_out=%v notices=%d", stage, code, elapsed, calls.waits, result.TimedOut, len(result.HeldNotices))
	if code != 0 || elapsed != want || result.TimedOut || len(result.HeldNotices) != 1 || result.HeldNotices[0].NodeID != "other" {
		t.Fatal("continuation missed new native sibling", out.String(), diagnostic.String())
	}
	calls.require(t, 2, 2)
}

func (g refusalGap) deliver(t *testing.T, f *heldStatusFixture, calls *refusalWaitCalls, done <-chan int) {
	t.Helper()
	synctest.Wait()
	if calls.waits != 2 || len(done) != 0 {
		t.Fatal("continuation did not keep its question open", calls, len(done))
	}
	<-time.NewTimer(500 * time.Millisecond).C
	f.publish(g.ready)
	for _, h := range g.rows {
		if h.NodeID == "other" {
			if err := f.svc.Held(t.Context(), h.HeldNotice); err != nil {
				t.Fatal("publish real native hold observation", err)
			}
		}
	}
}
