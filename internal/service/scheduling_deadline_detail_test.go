package service_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSchedulingDeadlineDetailReachesRunAndLogs(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		for _, reason := range []string{"Timed out waiting for CPU", "Timed out waiting for memory", "Timed out waiting for node"} {
			t.Run(reader.Identity+reason, func(t *testing.T) { checkSchedulingDeadlinePublic(t, reader, reason) })
		}
	}
}

func checkSchedulingDeadlinePublic(t *testing.T, reader actor.Actor, reason string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", WaitSeconds: new(int64(600)), CPURequest: "3020m", MemoryRequest: "576Mi", Constraints: []string{"cpu", "memory", "private-SENTINEL"}}
	r.DisplayReason, r.Diagnostic, r.Detail = reason, d, "private-SENTINEL"
	f.store.native.SeedRun(r)
	step := stepmodel.RunStep{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: reason, Detail: "private-SENTINEL", Diagnostic: d}
	// Retained JSON must supply all public detail after native Pods are gone.
	raw, err := json.Marshal(step)
	if err != nil {
		t.Fatal(err)
	}
	var restored stepmodel.RunStep
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{restored})
	got, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, detail := range []string{got.Detail, got.Steps[0].Detail, service.NativeLogMeta(got.Steps[0], logcontract.Meta{}).Detail} {
		requireSchedulingDeadlineDetail(t, detail)
	}
	if got.DisplayReason != reason || got.Steps[0].DisplayReason != reason || len(reason) > 40 || stepmodel.NativeWait(reason) {
		t.Fatal("terminal reason changed", got)
	}
	if *got.Steps[0].Diagnostic.WaitSeconds != 600 || got.Steps[0].Diagnostic.CPURequest != "3020m" {
		t.Fatal("public facts lost", got.Steps[0].Diagnostic)
	}
	assertNativeDisclosure(t, got)
}

func requireSchedulingDeadlineDetail(t *testing.T, detail string) {
	t.Helper()
	for _, want := range []string{"before any container started", "Waited 600 seconds", "Pod requested CPU 3020m, memory 576Mi.", "Lower the CPU request in YAML to typical use", "insufficient CPU", "insufficient memory"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("missing %q in %q", want, detail)
		}
	}
	if strings.Contains(detail, "SENTINEL") {
		t.Fatal("raw detail disclosed", detail)
	}
}

func TestSchedulingDeadlineDetailRejectsOpaqueValues(t *testing.T) {
	for _, source := range []string{"pod", "foreign-SENTINEL"} {
		d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: source, WaitSeconds: new(int64(-1)), CPURequest: "1\nSENTINEL", MemoryRequest: strings.Repeat("1", 100), Constraints: []string{"SENTINEL"}}
		got := service.NativeLogMeta(stepmodel.RunStep{DisplayReason: "Timed out waiting for CPU\nSENTINEL", Detail: "SENTINEL", Diagnostic: d}, logcontract.Meta{})
		if got.Reason != "" || strings.Contains(got.Detail, "SENTINEL") || strings.Contains(got.Detail, "-1") {
			t.Fatal("untrusted retained values disclosed", got)
		}
		if source == "pod" && (!strings.Contains(got.Detail, "duration unavailable") || !strings.Contains(got.Detail, "requests unavailable")) {
			t.Fatal("missing facts became zero", got)
		}
	}
}

func TestExecutionDeadlineDetailKeepsWording(t *testing.T) {
	step := stepmodel.RunStep{DisplayReason: "step timed out", Detail: "opaque-SENTINEL", Diagnostic: &stepmodel.NativeDiagnostic{Cause: "deadline", Source: "pod"}}
	got := service.NativeLogMeta(step, logcontract.Meta{})
	if got.Reason != "step timed out" || got.Detail != "The native step exceeded its deadline." {
		t.Fatal("execution deadline wording changed", got)
	}
}

func TestSchedulingDeadlineDetailRedactsRecordedPlacement(t *testing.T) {
	raw, err := os.ReadFile("../argojob/testdata/unschedulable-pod-events.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Events []struct {
			Message string `json:"message"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", WaitSeconds: new(int64(600)), Constraints: []string{"affinity"}}
	got := service.NativeLogMeta(stepmodel.RunStep{DisplayReason: "Timed out waiting for node", Detail: fixture.Events[0].Message, Diagnostic: d}, logcontract.Meta{})
	if !strings.Contains(got.Detail, "affinity constraint") || strings.Contains(got.Detail, "affinity/selector") || strings.Contains(got.Detail, fixture.Events[0].Message) {
		t.Fatal("raw placement message crossed public detail boundary", got)
	}
}
