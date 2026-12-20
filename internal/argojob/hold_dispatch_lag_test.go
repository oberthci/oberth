package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func TestResumeReceiptStaysHeldForFiveSeconds(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = laggedHelperReply(t, f, 5*time.Second, `{"t":"rerunning","generation":1,"operation_id":"cycle-1"}`)
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		start := clock.RealClock{}.Now()
		err := e.HoldResume(ctx, f.request)
		if elapsed := (clock.RealClock{}).Since(start); err != nil || elapsed < 5*time.Second || elapsed > 6*time.Second {
			t.Fatalf("resume at %s: %v", elapsed, err)
		}
	})
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("expected one recorded dispatch", f.dispatches, f.writes, f.pods.Deletes)
	}
}

func TestResumeFindsRunningReceiptAfterSilentSweep(t *testing.T) {
	f, native := laggedDispatch(t, 0, 0)
	duringSweep := f.pods.ExecFunc
	var sent time.Time
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			sent = clock.RealClock{}.Now()
		}
		if native.dispatched && (clock.RealClock{}).Since(sent) >= 5*time.Second {
			want := []string{"status", "--pod-uid", f.request.Hold.PodUID, "--generation", "1", "--operation-id", "cycle-1"}
			if !slices.Equal(q.Command[1:], want) {
				t.Errorf("recovery asked for a different receipt: %v", q.Command)
				return errors.New("unexpected recovery request")
			}
			_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"rerunning","generation":1,"operation_id":"cycle-1"}`)
			return err
		}
		return duringSweep(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		err := e.HoldResume(ctx, f.request)
		if elapsed := (clock.RealClock{}).Since(sent); err != nil || elapsed < 5*time.Second || elapsed > 6*time.Second {
			t.Fatalf("resume did not read the running receipt after %s: %v", elapsed, err)
		}
	})
	if native.reads == 0 || f.dispatches != 1 || f.writes != 1 {
		t.Fatal("test did not exercise the controller fallback and one dispatch", native.reads, f.dispatches, f.writes)
	}
}

func TestResumeWhileExactReceiptIsCheckingDoesNotDispatchAgain(t *testing.T) {
	f := liveResume(t)
	if _, err := f.acceptCycle(t.Context()); err != nil {
		t.Fatal(err)
	}
	compositionOK(t, f.dispatchCycle(t.Context()))
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			f.dispatches++
			return errors.New("unexpected second dispatch")
		}
		if len(q.Command) == 8 {
			_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"held","generation":1,"operation_id":"cycle-1","checking":true}`)
			return err
		}
		return f.transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		requireUnconfirmedAnswer(t, publicerr.Classify(e.HoldResume(ctx, f.request)), f.request.Binding.RunID)
	})
	if f.dispatches != 0 {
		t.Fatal("sent another request for a receipt that was being checked", f.dispatches)
	}
}

func laggedHelperReply(t *testing.T, f *liveResumeFixture, delay time.Duration, reply string) func(context.Context, argojob.ExecRequest) error {
	t.Helper()
	var sent time.Time
	return func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			f.dispatches++
			sent = clock.RealClock{}.Now()
			return errors.New("lost exec reply")
		}
		if sent.IsZero() {
			return f.transport(ctx, q)
		}
		want := []string{"status", "--pod-uid", f.request.Hold.PodUID, "--generation", "1", "--operation-id", "cycle-1"}
		if !slices.Equal(q.Command[1:], want) {
			t.Errorf("recovery did not read the exact receipt: %v", q.Command)
			return errors.New("unexpected recovery request")
		}
		if (clock.RealClock{}).Since(sent) < delay {
			return f.transport(ctx, q)
		}
		_, err := fmt.Fprintln(q.Err, "oberth-hold: "+reply)
		return err
	}
}

func TestResumeUnconfirmedReportsRecordedState(t *testing.T) {
	checkResumeUnconfirmed(t, "no receipt")
}

func checkResumeUnconfirmed(t *testing.T, state string) {
	t.Helper()
	f, native := laggedDispatch(t, 0, 0)
	if state == "helper still held" {
		f.pods.ExecFunc = laggedHelperReply(t, f, time.Minute, "")
	}
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		start := clock.RealClock{}.Now()
		problem := publicerr.Classify(e.HoldResume(ctx, f.request))
		requireUnconfirmedAnswer(t, problem, f.request.Binding.RunID)
		if elapsed := (clock.RealClock{}).Since(start); elapsed != 4*time.Second {
			t.Fatal("recovery did not use the caller's budget", elapsed)
		}
	})
	if f.dispatches != 1 || f.writes != 1 || state == "helper still held" && native.reads != 0 {
		t.Fatal("replayed dispatch or replaced the helper receipt", f.dispatches, f.writes, native.reads)
	}
	line := logs.String()
	if strings.Count(line, "hold dispatch unconfirmed") != 1 || !strings.Contains(line, `receipt="`+state+`"`) || strings.Contains(line, "lost exec reply") {
		t.Fatal("unexpected recovery log", line)
	}
}

func requireUnconfirmedAnswer(t *testing.T, problem *publicerr.Error, id string) {
	t.Helper()
	remedy := "Run oberth run wait " + id + " --until held and do not send the patch again."
	if problem.Code() != publicerr.Unavailable || problem.Reason() != "resume recorded without dispatch proof" || problem.Remedy() != remedy {
		t.Fatal("unclear dispatch lost the recorded state or command", problem)
	}
}

func TestResumeRecoverySettlesOnExactRefusalOrClosed(t *testing.T) {
	for _, tc := range []struct {
		name, frame, reason string
		elapsed             time.Duration
	}{
		{"refused", `{"t":"refused","generation":1,"operation_id":"cycle-1","refusal":"hold_input_changed"}`, "input artifact changed", 5 * time.Second},
		{"closed", `{"t":"closed","generation":1,"operation_id":"cycle-1"}`, "resume recorded without dispatch proof", 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := liveResume(t)
			f.pods.ExecFunc = laggedHelperReply(t, f, 5*time.Second, tc.frame)
			e := newTestExecutor(t, f.config)
			synctest.Test(t, func(t *testing.T) {
				start := clock.RealClock{}.Now()
				got := publicerr.Classify(e.HoldResume(t.Context(), f.request))
				if got.Reason() != tc.reason || (clock.RealClock{}).Since(start) != tc.elapsed {
					t.Fatal("unexpected recovery result or duration", got)
				}
			})
			if f.dispatches != 1 || f.writes != 1 {
				t.Fatal("dispatch repeated", f.dispatches, f.writes)
			}
		})
	}
}

func TestResumeRecoveryWaitsForNativeCompletion(t *testing.T) {
	for _, code := range []int{0, 7} {
		for _, read := range []int{1, 3, 80, 0} {
			t.Run(fmt.Sprintf("exit%d/read%d", code, read), func(t *testing.T) {
				checkLaggedDispatch(t, code, read, 30*time.Second)
			})
		}
	}
}

func TestResumeRecoveryNativeReadsRespectCallerDeadline(t *testing.T) {
	checkLaggedDispatch(t, 0, 0, 3*time.Second)
}

func checkLaggedDispatch(t *testing.T, code, completeOn int, budget time.Duration) {
	t.Helper()
	f, native := laggedDispatch(t, code, completeOn)
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		if budget < 30*time.Second {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, budget+time.Second)
			defer cancel()
		}
		start := clock.RealClock{}.Now()
		err := e.HoldResume(ctx, f.request)
		elapsed := clock.RealClock{}.Now().Sub(start)
		if elapsed > budget || completeOn == 0 && elapsed != budget {
			t.Fatal("native recovery did not respect shared budget", elapsed, budget)
		}
		checkLaggedResult(t, native, err, elapsed)
		t.Logf("exit=%d completion read=%d reads=%d elapsed=%s result=%v", code, completeOn, native.reads, elapsed, err)
	})
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("recovery replayed or replaced dispatch", f.dispatches, f.writes, f.pods.Deletes)
	}
}

func checkLaggedResult(t *testing.T, native *laggedDispatchWorkflow, err error, elapsed time.Duration) {
	t.Helper()
	if native.completeOn == 0 {
		if err == nil || publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" || native.reads < 2 {
			t.Fatal("incomplete dispatch was not unknown after repeated reads", err, native.reads)
		}
		return
	}
	if err != nil || native.reads != native.completeOn {
		t.Fatal("final native outcome was not accepted immediately", err, native.reads)
	}
	if native.completeOn > 1 && elapsed < 2500*time.Millisecond+time.Duration(native.completeOn-1)*250*time.Millisecond {
		t.Fatal("native recovery reads were not paced", elapsed, native.reads)
	}
}

func TestResumeLiveReplyDoesNotReadNativeRecovery(t *testing.T) {
	f, native := laggedDispatch(t, 0, 1)
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			native.dispatched = true
		}
		return f.transport(ctx, q)
	}
	compositionOK(t, newTestExecutor(t, f.config).HoldResume(t.Context(), f.request))
	if native.reads != 0 || f.dispatches != 1 {
		t.Fatal("acknowledged rerun consulted native recovery", native.reads, f.dispatches)
	}
}

func laggedDispatch(t *testing.T, code, completeOn int) (*liveResumeFixture, *laggedDispatchWorkflow) {
	t.Helper()
	f := liveResume(t)
	native := &laggedDispatchWorkflow{Workflows: f.config.Workflows, node: f.request.Hold.NodeID, podUID: f.request.Hold.PodUID, code: code, completeOn: completeOn}
	f.config.Workflows = native
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if native.dispatched {
			return errors.New("container already exited")
		}
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		f.dispatches++
		native.dispatched = true
		return errors.New("lost exec reply")
	}
	return f, native
}

type laggedDispatchWorkflow struct {
	argojob.Workflows
	node, podUID            string
	code, completeOn, reads int
	dispatched              bool
	onRead                  func()
}

func (w *laggedDispatchWorkflow) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.Workflow, error) {
	native, err := w.Workflows.Get(ctx, name, opts)
	if err != nil || !w.dispatched {
		return native, err
	}
	w.reads++
	if w.onRead != nil {
		w.onRead()
	}
	if w.completeOn == 0 || w.reads < w.completeOn {
		return native, nil
	}
	n := native.Status.Nodes[w.node]
	n.Phase = wf.NodeSucceeded
	outcome := "passed"
	if w.code != 0 {
		n.Phase, outcome = wf.NodeFailed, "failed"
	}
	terminal := outcome
	if w.code != 0 {
		terminal = ""
	}
	receipt := fmt.Sprintf(`{"pod_uid":%q,"generation":1,"outcome":%q,"result":{"generation":1,"operation_id":"cycle-1","outcome":%q,"exit_code":%d}}`, w.podUID, terminal, outcome, w.code)
	n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(receipt)}}}
	native.Status.Nodes[w.node] = n
	return native, nil
}

func TestResumeRecoveryPollRate(t *testing.T) {
	const parallel = 5
	fixtures := make([]*liveResumeFixture, parallel)
	natives := make([]*laggedDispatchWorkflow, parallel)
	executors := make([]*argojob.Executor, parallel)
	for i := range fixtures {
		fixtures[i], natives[i] = laggedDispatch(t, 0, 0)
		executors[i] = newTestExecutor(t, fixtures[i].config)
	}
	synctest.Test(t, func(t *testing.T) {
		start := clock.RealClock{}.Now()
		buckets := map[time.Duration]int{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for i, f := range fixtures {
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if natives[i].dispatched {
					mu.Lock()
					buckets[clock.RealClock{}.Now().Sub(start)/time.Second]++
					mu.Unlock()
				}
				return transport(ctx, q)
			}
			natives[i].onRead = func() {
				mu.Lock()
				buckets[clock.RealClock{}.Now().Sub(start)/time.Second]++
				mu.Unlock()
			}
			e := executors[i]
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if err := e.HoldResume(ctx, f.request); publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		for second, reads := range buckets {
			if reads > 25 {
				t.Errorf("five resumes made %d recovery reads in second %d; limit 25", reads, second)
			}
		}
	})
}

// A step under repair stays visible: its resume can still be refused.
func TestLiveHoldStaysListedWhileItsResumeRuns(t *testing.T) {
	f, e, _, _ := probeActionFixture(t)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	var during []model.LiveHold
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			rows, err := e.LiveHolds(ctx, r)
			compositionOK(t, err)
			during = rows
		}
		return f.transport(ctx, q)
	}
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if len(during) != 1 || during[0].State != "held" || during[0].Actionable || during[0].Reason != model.HoldResumeRecordedReason {
		t.Error("running resume hid its hold or offered it again", during)
	}
	after, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if len(after) != 0 {
		t.Error("confirmed resume left an unclear hold", after)
	}
}

func TestLiveHoldDoesNotReuseReceiptDuringOrAfterUnconfirmedResume(t *testing.T) {
	f, e, _, now := probeActionFixture(t)
	b := f.request.Binding
	read := func(ctx context.Context, actionable bool) {
		t.Helper()
		r, err := f.config.Runs.Run(ctx, b.RunID)
		compositionOK(t, err)
		rows, err := e.LiveHolds(ctx, r)
		compositionOK(t, err)
		if got := slices.ContainsFunc(rows, func(h model.LiveHold) bool { return h.Actionable }); got != actionable {
			t.Errorf("live hold actionable=%v, want %v", got, actionable)
		}
	}
	read(t.Context(), true)
	delayed := laggedHelperReply(t, f, 0, `{"t":"held","generation":1,"operation_id":"cycle-1","checking":true}`)
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			read(ctx, false)
		}
		return delayed(ctx, q)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := e.HoldResume(ctx, f.request); publicerr.Classify(err).Code() != publicerr.Unavailable {
			t.Fatal("expected unclear dispatch", err)
		}
		read(ctx, false)
	})
	f.pods.ExecFunc = f.transport
	*now = now.Add(time.Second)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), b))
	read(t.Context(), true)
	if f.dispatches != 1 {
		t.Fatal("hold reads redispatched the patch", f.dispatches)
	}
}
