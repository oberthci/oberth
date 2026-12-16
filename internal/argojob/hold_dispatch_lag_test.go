package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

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
		if err == nil || publicerr.Classify(err).Reason() != "fix dispatch unknown" || native.reads < 2 {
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
				if err := e.HoldResume(ctx, f.request); publicerr.Classify(err).Reason() != "fix dispatch unknown" {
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
