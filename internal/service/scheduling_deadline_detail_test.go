package service_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestSchedulingDeadlineDetailReachesRunAndLogs(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		for _, resource := range []string{"cpu", "memory", "node"} {
			t.Run(reader.Identity+resource, func(t *testing.T) { checkSchedulingDeadlinePublic(t, reader, resource) })
		}
	}
}

func checkSchedulingDeadlinePublic(t *testing.T, reader actor.Actor, resource string) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	name, request, constraint := "a node", int64(0), "affinity"
	if resource == "cpu" {
		name, request, constraint = "CPU", 3020, "cpu"
	}
	if resource == "memory" {
		name, request, constraint = "memory", 576<<20, "memory"
	}
	reason := "Timed out waiting for " + name
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", TransitionAt: new(at()), ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-10 * time.Minute), Resource: resource, Request: request}, Constraints: []string{constraint, "private-SENTINEL"}}
	r.DisplayReason, r.Diagnostic, r.Detail = reason, d, "private-SENTINEL"
	// A later workflow finish must not extend the scheduling wait.
	r.FinishedAt = new(at().Add(time.Hour))
	f.store.native.SeedRun(r)
	step := stepmodel.RunStep{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: reason, Detail: "private-SENTINEL", Diagnostic: d, FinishedAt: new(at())}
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
	list, err := f.s.RunList(t.Context(), reader, viewQuery{})
	if err != nil || len(list.Runs) != 1 {
		t.Fatal(list, err)
	}
	for _, detail := range []string{got.Detail, list.Runs[0].Detail, got.Steps[0].Detail, service.NativeLogMeta(got.Steps[0], logcontract.Meta{}).Detail} {
		requireSchedulingDeadlineDetail(t, detail, resource)
	}
	if got.DisplayReason != reason || got.Steps[0].DisplayReason != reason {
		t.Fatal("terminal reason changed", got)
	}
	if got.Steps[0].Diagnostic.ResourceWait.Request != request {
		t.Fatal("public facts lost", got.Steps[0].Diagnostic)
	}
	assertNativeDisclosure(t, got)
	requireResourceWaitUnchanged(t, f, r)
}

func requireSchedulingDeadlineDetail(t *testing.T, detail, resource string) {
	t.Helper()
	want := []string{"before any container started", "Waited 10 min"}
	switch resource {
	case "cpu":
		want = append(want, "Pod requested 3.02 CPU (including the Argo sidecar).", "Lower the CPU request", "insufficient CPU")
	case "memory":
		want = append(want, "Pod requested 576.0 MiB memory (including the Argo sidecar).", "Lower the memory request", "insufficient memory")
	case "node":
		want = append(want, "affinity constraint", "Review the scheduling constraints shown above.")
	}
	for _, text := range want {
		if !strings.Contains(detail, text) {
			t.Fatalf("missing %q in %q", text, detail)
		}
	}
	if strings.Contains(detail, "SENTINEL") || (resource != "cpu" && strings.Contains(detail, "Lower the CPU")) || (resource == "node" && strings.Contains(detail, "Lower the")) {
		t.Fatal("incorrect guidance or raw detail disclosed", detail)
	}
}

func TestSchedulingDeadlineDetailRejectsOpaqueValues(t *testing.T) {
	for _, source := range []string{"pod", "foreign-SENTINEL"} {
		d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: source, ResourceWait: &stepmodel.ResourceWaitFact{Resource: "SENTINEL", Request: -1}, Constraints: []string{"SENTINEL"}}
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
	for _, source := range []string{"pod", "node"} {
		step := stepmodel.RunStep{DisplayReason: "step timed out", Detail: "opaque-SENTINEL", Diagnostic: &stepmodel.NativeDiagnostic{Cause: "deadline", Source: source}}
		got := service.NativeLogMeta(step, logcontract.Meta{})
		want := "The native step exceeded its deadline."
		if source == "node" {
			want = "Scheduling state unavailable"
		}
		if got.Reason != "step timed out" || got.Detail != want {
			t.Fatal("deadline wording changed", got)
		}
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
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", Constraints: []string{"affinity"}}
	got := service.NativeLogMeta(stepmodel.RunStep{DisplayReason: "Timed out waiting for a node", Detail: fixture.Events[0].Message, Diagnostic: d}, logcontract.Meta{})
	if !strings.Contains(got.Detail, "affinity constraint") || strings.Contains(got.Detail, "affinity/selector") || strings.Contains(got.Detail, fixture.Events[0].Message) {
		t.Fatal("raw placement message crossed public detail boundary", got)
	}
}

func TestSchedulingDeadlineHumanDurationUsesFrozenEndpoint(t *testing.T) {
	for _, tc := range []struct {
		age  time.Duration
		want string
	}{
		{59 * time.Second, "less than 1 min"}, {time.Minute, "1 min"}, {time.Hour, "1 h"}, {2*time.Hour + 41*time.Minute, "2 h 41 min"},
	} {
		d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-tc.age), Resource: "cpu", Request: 3020}, Constraints: []string{"cpu"}}
		step := stepmodel.RunStep{Diagnostic: d, FinishedAt: new(at())}
		got := service.NativeLogMeta(step, logcontract.Meta{})
		if !strings.Contains(got.Detail, "Waited "+tc.want+" for scheduling.") {
			t.Fatal("duration format changed", got)
		}
		step.FinishedAt = new(d.ResourceWait.Since.Add(-time.Second))
		if got := service.NativeLogMeta(step, logcontract.Meta{}); !strings.Contains(got.Detail, "duration unavailable") {
			t.Fatal("reversed timestamps fabricated duration", got)
		}
	}
}

func TestSchedulingDeadlineDetailNamesBothResourceShortages(t *testing.T) {
	d := &stepmodel.NativeDiagnostic{Cause: "node_deadline", Source: "pod", ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "cpu", Request: 3020}, Constraints: []string{"cpu", "memory"}}
	got := service.NativeLogMeta(stepmodel.RunStep{DisplayReason: "Timed out waiting for CPU", Diagnostic: d, FinishedAt: new(at())}, logcontract.Meta{})
	if !strings.Contains(got.Detail, "Lower the CPU and memory requests in YAML to typical use if appropriate.") || !strings.Contains(got.Detail, "Pod requested 3.02 CPU (including the Argo sidecar).") {
		t.Fatal("combined shortages lost guidance or changed the retained request", got)
	}
}
