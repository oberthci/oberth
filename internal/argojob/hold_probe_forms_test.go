package argojob

import (
	"context"
	"errors"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

const probeNoTaskID = "error executing command in container: failed to exec in container: failed to load task: no running task found: not found"

func TestHoldProbeEndedLoadWithoutTaskID(t *testing.T) {
	checkEndedProbeForm(t, apierrors.NewInternalError(errors.New(probeNoTaskID)), false)
}

func TestHoldProbeEndedRepeatedCreateExec(t *testing.T) {
	checkEndedProbeForm(t, apierrors.NewInternalError(errors.New(probeExecTaskMissing)), false)
}

func TestHoldProbeEndedDeadlineDuringCancellation(t *testing.T) {
	checkEndedProbeForm(t, apierrors.NewInternalError(errors.New("context deadline exceeded")), true)
	checkEndedProbeForm(t, context.DeadlineExceeded, true)
}

func checkEndedProbeForm(t *testing.T, failure error, cancelling bool) {
	t.Helper()
	for _, state := range []string{"ended", "running", "replacement", "restarted", "waiting", "sidecar ended", "missing pod", "no cache"} {
		t.Run(state, func(t *testing.T) {
			f := newAmbiguousProbe(t)
			p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: f.candidate.observation.hold.PodName, UID: types.UID(f.candidate.key.uid)}}
			p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 0}}}}
			w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: f.candidate.observation.workflow}}
			if cancelling {
				w.Spec.Shutdown = wf.ShutdownStrategyTerminate
			}
			p = endedProbePodState(p, state)
			if state != "no cache" {
				f.e.config.Cache = endedProbeCache{pod: p, workflow: w}
			}
			want, first := "ERROR", "ERROR"
			switch {
			case state == "ended":
				want, first = "DEBUG", "DEBUG"
			case !cancelling && state != "running":
				first = "DEBUG"
			}
			// Every completed failure keeps the same receipt and backoff,
			// including repetitions after an unrelated failure.
			f.probe(t, failure, first)
			f.probe(t, errors.New("stream reset by peer"), "ERROR")
			f.probe(t, failure, want)
			f.probe(t, failure, want)
			memo := f.e.holdObservations[f.candidate.key]
			if !memo.hold.AvailabilityUnknown || memo.hold.Actionable || memo.backoff != 8*time.Second || !memo.next.Equal(memo.probed.Add(memo.backoff)) {
				t.Fatal("log level changed hold decisions or timing", memo)
			}
			f.probe(t, nil, "")
			f.probe(t, failure, first)
			if cancelling {
				w.Spec.Shutdown = ""
				f.probe(t, failure, "ERROR")
			}
		})
	}
}

type endedProbeCache struct {
	Cache
	pod      *core.Pod
	workflow *wf.Workflow
}

func (c endedProbeCache) Pods(string) []*core.Pod {
	if c.pod == nil {
		return nil
	}
	return []*core.Pod{c.pod.DeepCopy()}
}

func (c endedProbeCache) Workflow(string) (*wf.Workflow, bool) {
	return c.workflow.DeepCopy(), true
}

func endedProbePodState(p *core.Pod, state string) *core.Pod {
	switch state {
	case "running":
		p.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	case "replacement":
		p.UID = "replacement"
	case "restarted":
		p.Status.ContainerStatuses[0].RestartCount++
	case "waiting":
		p.Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{}}
	case "sidecar ended":
		p.Status.ContainerStatuses[0].Name = "sidecar"
	case "missing pod":
		p = nil
	}
	return p
}

const probeExecDeleted = `error executing command in container: failed to exec in container: failed to create exec "exec-id": cannot exec in a deleted state`

func TestHoldProbeEndedDeletedState(t *testing.T) {
	checkEndedProbeForm(t, apierrors.NewInternalError(errors.New(probeExecDeleted)), false)
}
