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
	argoclient "github.com/argoproj/argo-workflows/v4/pkg/client/clientset/versioned/fake"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

func TestResumeHelperReceiptBeforeSlowController(t *testing.T) {
	for _, code := range []int{0, 7} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f, native := taskResultDispatch(t, code, "")
			e := newTestExecutor(t, f.config)
			synctest.Test(t, func(t *testing.T) {
				start := (clock.RealClock{}).Now()
				err := e.HoldResume(t.Context(), f.request)
				elapsed := (clock.RealClock{}).Now().Sub(start)
				if err != nil || elapsed > time.Second {
					t.Fatal("helper receipt waited for controller", elapsed, err)
				}
			})
			if native.reads != 1 || f.dispatches != 1 || f.writes != 1 {
				t.Fatal("controller wait or repeated dispatch", native.reads, f.dispatches, f.writes)
			}
		})
	}
}

func taskResultDispatch(t *testing.T, code int, change string) (*liveResumeFixture, *laggedDispatchWorkflow) {
	t.Helper()
	f, native := laggedDispatch(t, code, 0)
	w := native.Workflows.(*fake.Workflows).Object
	result := &wf.WorkflowTaskResult{ObjectMeta: meta.ObjectMeta{Name: f.request.Hold.NodeID, Namespace: w.Namespace,
		Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID}}}}
	result.Outputs = nativeDispatchReceipt(t, f.request.Hold, change)
	if code != 0 {
		result.Outputs = nativeDispatchReceipt(t, f.request.Hold, "")
		body := fmt.Sprintf(`{"pod_uid":%q,"generation":2,"outcome":"","result":{"generation":1,"operation_id":"cycle-1","outcome":"failed","exit_code":7}}`, f.request.Hold.PodUID)
		result.Outputs.Parameters[0].Value = wf.AnyStringPtr(body)
	}
	switch change {
	case "missing":
		result.Outputs = nil
	case "wrong owner":
		result.OwnerReferences[0].UID = "other"
	case "no owner":
		result.OwnerReferences = nil
	case "wrong label":
		result.Labels["workflows.argoproj.io/workflow"] = "other"
	case "wrong result node":
		result.Name = "other"
	case "wrong namespace":
		result.Namespace = "other"
	}
	client := argoclient.NewSimpleClientset(result)
	f.config.TaskResults = client.ArgoprojV1alpha1().WorkflowTaskResults(w.Namespace)
	return f, native
}

func TestResumeHelperReceiptIdentity(t *testing.T) {
	for _, change := range []string{"missing", "malformed", "wrong owner", "no owner", "wrong label", "wrong result node", "wrong namespace", "wrong receipt pod", "wrong generation", "wrong operation", "no result", "passed nonzero", "failed zero", "abandoned", "node restarted", "container restarted", "wrong workflow", "wrong pod"} {
		t.Run(change, func(t *testing.T) {
			f, native := taskResultDispatch(t, 0, change)
			transport := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				err := transport(ctx, q)
				if q.Command[1] == "rerun" {
					w := native.Workflows.(*fake.Workflows).Object
					n := w.Status.Nodes[f.request.Hold.NodeID]
					switch change {
					case "node restarted":
						n.FailedPodRestarts = 1
					case "container restarted":
						f.pods.Object.Status.ContainerStatuses[0].RestartCount = 1
					case "wrong workflow":
						w.UID = "other"
					case "wrong pod":
						f.pods.Object.UID = "other"
					}
					w.Status.Nodes[n.ID] = n
				}
				return err
			}
			e := newTestExecutor(t, f.config)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				if err := e.HoldResume(ctx, f.request); publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" {
					t.Fatal("unbound receipt accepted", err)
				}
			})
		})
	}
}

func TestResumeHeldReplyDoesNotWaitForController(t *testing.T) {
	checkResumeUnconfirmed(t, "helper still held")
}

type timedTaskResults struct {
	argojob.TaskResults
	ready       time.Time
	unavailable bool
	onRead      func()
}

func (r *timedTaskResults) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.WorkflowTaskResult, error) {
	if r.onRead != nil {
		r.onRead()
	}
	if r.unavailable || (clock.RealClock{}).Now().Before(r.ready) {
		return nil, errors.New("receipt unavailable")
	}
	return r.TaskResults.Get(ctx, name, opts)
}

func TestResumeHelperReceiptArrivesDuringNativeFallback(t *testing.T) {
	f, _ := taskResultDispatch(t, 0, "")
	results := &timedTaskResults{TaskResults: f.config.TaskResults}
	f.config.TaskResults = results
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		start := (clock.RealClock{}).Now()
		results.ready = start.Add(4 * time.Second)
		if err := e.HoldResume(t.Context(), f.request); err != nil {
			t.Fatal(err)
		}
		elapsed := (clock.RealClock{}).Now().Sub(start)
		if elapsed < 4*time.Second || elapsed > 5*time.Second {
			t.Fatal("receipt was not accepted within one second of arrival", elapsed)
		}
	})
}

func TestResumeTaskResultUnavailableKeepsNativeFallback(t *testing.T) {
	f, native := laggedDispatch(t, 0, 3)
	f.config.TaskResults = &timedTaskResults{unavailable: true}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		if err := e.HoldResume(t.Context(), f.request); err != nil || native.reads != 3 {
			t.Fatal("native fallback lost", native.reads, err)
		}
	})
}

func TestResumeTaskReceiptPollRate(t *testing.T) {
	fixtures := make([]*liveResumeFixture, 5)
	natives := make([]*laggedDispatchWorkflow, 5)
	executors := make([]*argojob.Executor, 5)
	readers := make([]*timedTaskResults, 5)
	for i := range fixtures {
		fixtures[i], natives[i] = laggedDispatch(t, 0, 0)
		readers[i] = &timedTaskResults{unavailable: true}
		fixtures[i].config.TaskResults = readers[i]
		executors[i] = newTestExecutor(t, fixtures[i].config)
	}
	synctest.Test(t, func(t *testing.T) {
		start := (clock.RealClock{}).Now()
		buckets := map[time.Duration]int{}
		var mu sync.Mutex
		read := func() { mu.Lock(); buckets[(clock.RealClock{}).Now().Sub(start)/time.Second]++; mu.Unlock() }
		var wg sync.WaitGroup
		for i, f := range fixtures {
			previous := f.pods.ExecFunc
			f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
				if natives[i].dispatched {
					read()
				}
				return previous(ctx, q)
			}
			readers[i].onRead = read
			natives[i].onRead = read
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if err := executors[i].HoldResume(ctx, f.request); publicerr.Classify(err).Reason() != "resume recorded without dispatch proof" {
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

func TestResumeAfterFastExitReadsControllerUntilReceipt(t *testing.T) {
	f, native := laggedDispatch(t, 0, 2)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if native.dispatched {
			_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"closed","generation":1,"operation_id":"cycle-1"}`)
			return err
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		if err := e.HoldResume(t.Context(), f.request); err != nil {
			t.Fatal("fast rerun did not confirm dispatch from its final receipt", err)
		}
	})
	if native.reads != 2 || f.dispatches != 1 || f.writes != 1 {
		t.Fatal("receipt missing or dispatch repeated", native.reads, f.dispatches, f.writes)
	}
}
