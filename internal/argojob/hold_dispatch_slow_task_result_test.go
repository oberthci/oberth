package argojob_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

type slowTaskResults struct{ reads int }

func (r *slowTaskResults) Get(ctx context.Context, _ string, _ meta.GetOptions) (*wf.WorkflowTaskResult, error) {
	r.reads++
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestResumeSlowTaskResultKeepsFallback(t *testing.T) {
	for _, source := range []string{"helper", "native"} {
		for _, enabled := range []bool{false, true} {
			name := source + "/without-reader"
			if enabled {
				name = source + "/slow-reader"
			}
			t.Run(name, func(t *testing.T) {
				checkSlowTaskResultFallback(t, source, enabled)
			})
		}
	}
}

func checkSlowTaskResultFallback(t *testing.T, source string, enabled bool) {
	t.Helper()
	f, native := laggedDispatch(t, 0, 1)
	if source == "helper" {
		f.unknown = true
		f.pods.ExecFunc = f.transport
	}
	reader := &slowTaskResults{}
	if enabled {
		f.config.TaskResults = reader
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := (clock.RealClock{}).Now()
		err := e.HoldResume(ctx, f.request)
		elapsed := (clock.RealClock{}).Now().Sub(start)
		t.Logf("elapsed=%s receipt_reads=%d native_reads=%d result=%v", elapsed, reader.reads, native.reads, err)
		if err != nil || elapsed > 4*time.Second {
			t.Fatal("available fallback was lost or delayed", err, elapsed)
		}
	})
	if f.dispatches != 1 || f.writes != 1 || f.pods.Deletes != 0 {
		t.Fatal("recovery replayed or replaced dispatch", f.dispatches, f.writes, f.pods.Deletes)
	}
	if source == "native" && native.reads != 1 {
		t.Fatal("completed native receipt not read", native.reads)
	}
}

type slowReceiptValidation struct {
	argojob.Workflows
	dispatched *bool
}

func (w *slowReceiptValidation) Get(ctx context.Context, name string, opts meta.GetOptions) (*wf.Workflow, error) {
	if *w.dispatched {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return w.Workflows.Get(ctx, name, opts)
}

func TestResumeSlowTaskResultValidationKeepsFallback(t *testing.T) {
	f, _ := taskResultDispatch(t, 0, "")
	f.unknown = true
	f.pods.ExecFunc = f.transport
	f.config.Workflows = &slowReceiptValidation{Workflows: f.config.Workflows, dispatched: &f.accepted}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := (clock.RealClock{}).Now()
		if err := e.HoldResume(ctx, f.request); err != nil {
			t.Fatal("receipt validation suppressed live helper", err)
		}
		if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed > time.Second {
			t.Fatal("receipt validation consumed recovery budget", elapsed)
		}
	})
}

func TestResumeLiveReplySkipsSlowTaskResult(t *testing.T) {
	f, native := laggedDispatch(t, 0, 1)
	reader := &slowTaskResults{}
	f.config.TaskResults = reader
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "rerun" {
			native.dispatched = true
		}
		return f.transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		start := (clock.RealClock{}).Now()
		compositionOK(t, e.HoldResume(t.Context(), f.request))
		if elapsed := (clock.RealClock{}).Now().Sub(start); elapsed != 0 {
			t.Fatal("live reply incurred recovery delay", elapsed)
		}
	})
	if reader.reads != 0 || native.reads != 0 || f.dispatches != 1 || f.writes != 1 {
		t.Fatal("live reply entered recovery or repeated dispatch", reader.reads, native.reads, f.dispatches, f.writes)
	}
}
