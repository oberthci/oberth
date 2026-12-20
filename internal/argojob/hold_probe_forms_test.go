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
			case !cancelling:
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

// Wire forms of containerd v2.2.3 and v2.3.7 (CRI, runc-v2 shim) and runc v1.3.4
// and v1.4.2; heldRuntimeStateForms names the sources.
func TestHoldProbeRuntimeStateAfterHoldEnds(t *testing.T) {
	const prefix = "error executing command in container: failed to exec in container: "
	const create = `failed to create exec "exec-id": `
	const start = `failed to start exec "exec-id": `
	const wait = `failed to wait for process "exec-id": `
	const oci = start + "OCI runtime exec failed: exec failed: "
	for _, form := range []struct{ name, message string }{
		{"CRI created", "container is in CONTAINER_CREATED state"},
		{"CRI exited", "container is in CONTAINER_EXITED state"},
		{"CRI unknown", "container is in CONTAINER_UNKNOWN state"},
		{"CRI missing", `failed to find container "container-id" in store: not found`},
		{"metadata missing", `failed to get container spec: container "container-id" in namespace "k8s.io": not found`},
		{"task load missing", "failed to load task: no running task found: task task-id not found"},
		{"task load missing without ID", "failed to load task: no running task found: not found"},
		{"shim missing task", create + "task task-id not found"},
		{"shim missing container", create + "container not created: not found"},
		{"CRI missing at create", create + `an error occurred when try to find container "container-id": not found`},
		{"CRI missing sandbox at create", create + `an error occurred when try to find sandbox "sandbox-id": not found`},
		{"shim not created", wait + "container must be created: failed precondition"},
		{"shim stopped, unknown class", create + "cannot exec in a stopped state: unknown"},
		{"shim deleted, unknown class", create + "cannot exec in a deleted state: unknown"},
		{"stopped at start", start + "cannot exec in a stopped state"},
		{"missing while waiting", `failed while waiting for exec "exec-id": task task-id not found`},
		{"missing at kill", `failed to kill exec "exec-id": process does not exist exec-id: not found`},
		{"shim created", create + "cannot exec in a created state"},
		{"shim paused", create + "cannot exec in a paused state"},
		{"shim stopped", create + "cannot exec in a stopped state"},
		{"shim deleted", create + "cannot exec in a deleted state"},
		{"wait missing task", wait + "task task-id not found"},
		{"wait missing container", wait + "container not created: not found"},
		{"wait missing process", wait + "process does not exist exec-id: not found"},
		{"start missing task", start + "task task-id not found"},
		{"start missing container", start + "container not created: not found"},
		{"start missing process", start + "process does not exist exec-id: not found"},
		{"start init exited", start + "container container-id init process is not running: failed precondition"},
		{"start stopped", start + "cannot start a stopped process"},
		{"start deleted", start + "cannot start a deleted process"},
		{"runc stopped", oci + "cannot exec in a stopped container: unknown"},
		{"runc paused", oci + "cannot exec in a paused container (use --ignore-paused to override): unknown"},
		{"runc missing", oci + "container does not exist: unknown"},
		{"runc not running", oci + "container not running: unknown"},
	} {
		t.Run(form.name, func(t *testing.T) {
			checkEndedProbeForm(t, apierrors.NewInternalError(errors.New(prefix+form.message)), false)
		})
	}
}
