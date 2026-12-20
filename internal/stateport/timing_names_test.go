package stateport

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

// productionTiming is a watched step: each attempt has its own Pod and one start cause for each container.
func productionTiming(attempts, causes int) stepmodel.NativeTiming {
	const run, uid = "run-0cb07949bc3edcafff60a0ac1593cdd5", "3f0c1a52-6f0e-4a39-9f43-0a4f8e1f7c11"
	at := time.Date(2026, 12, 20, 16, 31, 13, 123456789, time.UTC)
	value := stepmodel.NativeTiming{WorkflowUID: uid, Process: "6HTJVQPH2JSHY4MWJB7HQKKUBG", Sequence: 4321, Cutoff: &at, Sources: []stepmodel.NativeCoverage{
		{Source: "workflow", Epoch: 3, Sequence: 4320, LastTrusted: &at, Healthy: true}, {Source: "pod", Epoch: 3, Sequence: 4321, LastTrusted: &at, Healthy: true}}}
	for i := range attempts {
		node := fmt.Sprintf("%s-%010d", run, i)
		value.Attempts = append(value.Attempts, stepmodel.NativeAttemptTiming{
			NodeID: node, NodeName: fmt.Sprintf("%s[0].browser-go(%d)", run, i), AssignedNode: "worker-node-one", PodUID: uid, PodName: run + "-browser-go-1040622079",
			QueuedObserved: &at, QueuedSource: "native_pending_observed", PodCreated: &at, PodScheduled: &at, ControllerStarted: &at, ControllerFinished: &at,
			Containers: []stepmodel.NativeContainerTiming{{Name: "main", CPU: &stepmodel.CPUUsage{CPUSeconds: 1234.567891, WallSeconds: 1234.567891234}, Started: &at, Finished: &at, CommandFinished: &at, CommandSource: "held_wrapper_receipt"}},
		})
		for _, container := range []string{"init", "init-artifact-oberth", "oberth-hold-install", "main"}[:causes] {
			value.Causes = append(value.Causes, stepmodel.NativeCauseInterval{NodeID: node, Container: container, Cause: "startup", PodUID: uid, Source: "pod", Epoch: 3, First: at, Last: at})
		}
	}
	return value
}

func TestProductionTimingRowsFitTheirBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ attempts, causes int }{{1, 4}, {2, 2}, {2, 4}, {4, 2}} {
		value := productionTiming(tc.attempts, tc.causes)
		got := BoundNativeTiming(value, "[0].browser-go")
		t.Logf("%d attempts with %d causes: %d bytes", tc.attempts, tc.causes, timingSize(value))
		if got.Omitted != (stepmodel.NativeOmissions{}) || got.Incomplete || len(got.Attempts) != tc.attempts || len(got.Causes) != tc.attempts*tc.causes {
			t.Errorf("%d attempts with %d causes lost evidence: attempts=%d causes=%d omitted=%+v", tc.attempts, tc.causes, len(got.Attempts), len(got.Causes), got.Omitted)
		}
	}
}

// onlyCausesDropped says that both attempts and both sources stayed and that every dropped cause is counted.
func onlyCausesDropped(got stepmodel.NativeTiming, dropped int) bool {
	return len(got.Attempts) == 2 && len(got.Sources) == 2 && len(got.Causes) == 8-dropped &&
		got.Omitted == stepmodel.NativeOmissions{Causes: uint64(dropped)} && got.Incomplete
}

func TestOversizedTimingRowDropsCausesNotItself(t *testing.T) {
	t.Parallel()
	path := strings.Repeat("p", 512)
	value := productionTiming(2, 4)
	for i := range value.Causes {
		value.Causes[i].NodeID = strings.Repeat("n", 3000)
	}
	value.Causes[0].Cause = "image"
	got := BoundNativeTiming(value, path)
	body, err := json.Marshal(got)
	if err != nil || len(body)+len(path)+512 > NativeTimingBytes {
		t.Fatal("row escaped its budget", len(body), err)
	}
	if !onlyCausesDropped(got, 7) {
		t.Fatalf("expected only dropped causes: attempts=%d sources=%d omitted=%+v incomplete=%v", len(got.Attempts), len(got.Sources), got.Omitted, got.Incomplete)
	}
	if !slices.ContainsFunc(got.Causes, func(c stepmodel.NativeCauseInterval) bool { return c.Cause == "image" }) {
		t.Fatal("an ordinary start outlived the image cause", got.Causes)
	}
	for i := range value.Causes {
		value.Causes[i].NodeID = strings.Repeat("n", NativeTimingBytes)
	}
	got = BoundNativeTiming(value, path)
	if !onlyCausesDropped(got, 8) {
		t.Fatalf("the row was dropped with its causes: attempts=%d sources=%d omitted=%+v", len(got.Attempts), len(got.Sources), got.Omitted)
	}
}
