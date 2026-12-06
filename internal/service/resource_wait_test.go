package service_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type waitReadAge struct {
	age      time.Duration
	duration string
	advisory bool
}
type waitReadResource struct {
	kind, name, quantity, allocatable string
	request, capacity                 int64
}

func TestResourceWaitDurationAndThresholdOnListAndGet(t *testing.T) {
	for _, resource := range []waitReadResource{
		{"cpu", "CPU", "3.9", "10.5", 3900, 10500},
		{"memory", "memory", "4 GiB", "16 GiB", 4 << 30, 16 << 30},
	} {
		for _, tc := range []waitReadAge{
			{-time.Minute, "less than 1 min", false},
			{0, "less than 1 min", false},
			{59 * time.Second, "less than 1 min", false},
			{time.Minute, "1 min", false},
			{30*time.Minute - time.Nanosecond, "29 min", false},
			{30 * time.Minute, "30 min", false},
			{30*time.Minute + time.Nanosecond, "30 min", true},
			{time.Hour, "1 h", true},
			{2*time.Hour + 41*time.Minute, "2 h 41 min", true},
			{49*time.Hour + time.Minute, "49 h 1 min", true},
		} {
			t.Run(resource.kind+tc.age.String(), func(t *testing.T) { checkResourceWaitRead(t, resource, tc) })
		}
	}
}

func checkResourceWaitRead(t *testing.T, resource waitReadResource, tc waitReadAge) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunQueued)
	r.DisplayReason = "not enough " + resource.name + " on any node"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{resource.kind}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-tc.age), Resource: resource.kind, Request: resource.request, Allocatable: resource.capacity}}
	// Use a fresh decoded value, as retained native JSON supplies the read.
	body, err := json.Marshal(r.Diagnostic)
	if err != nil {
		t.Fatal(err)
	}
	r.Diagnostic = nil
	if err := json.Unmarshal(body, &r.Diagnostic); err != nil {
		t.Fatal(err)
	}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepQueued, DisplayReason: r.DisplayReason, Diagnostic: r.Diagnostic}})
	before := f.store.Calls()
	list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil || len(list.Runs) != 1 {
		t.Fatal(list, err)
	}
	if f.store.Calls()["Steps"] != before["Steps"] {
		t.Fatal("list loaded steps for advice")
	}
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Waiting %s for %s %s; an observed node has %s allocatable.", tc.duration, resource.quantity, resource.name, resource.allocatable)
	advisory := ""
	if tc.advisory {
		advisory = "Consider a lower " + resource.name + " request in YAML."
	}
	for _, v := range []stepmodel.RunSummary{list.Runs[0].RunSummary, get.RunSummary} {
		requireResourceWaitRead(t, v, want, advisory)
		if v.DisplayReason != r.DisplayReason {
			t.Fatal("resource reason changed", v.DisplayReason)
		}
	}
	if !strings.Contains(get.Steps[0].Detail, want) {
		t.Fatal("step detail lost wait", get.Steps[0])
	}
	requireResourceWaitUnchanged(t, f, r)
}

func requireResourceWaitUnchanged(t *testing.T, f *fixture, r stateport.Run) {
	t.Helper()
	after, err := f.store.native.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Diagnostic, r.Diagnostic) || after.Advisory != "" || after.Detail != r.Detail {
		t.Fatal("read persisted elapsed text", after)
	}
}

func requireResourceWaitRead(t *testing.T, v stepmodel.RunSummary, want, advisory string) {
	t.Helper()
	if !strings.Contains(v.Detail, want) || v.Status != stepmodel.RunQueued || len(v.DisplayReason) > 40 || v.Advisory != advisory {
		t.Fatalf("wait projection: %+v; want %q advisory=%q", v, want, advisory)
	}
}

func TestResourceWaitReadAgesWithoutNativeUpdates(t *testing.T) {
	f := setup(t)
	now := at()
	f.c.Now = func() time.Time { return now }
	f.restart(t)
	r := f.seed(stepmodel.RunRunning)
	r.DisplayReason = "not enough CPU on any node"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"cpu"}, ResourceWait: &stepmodel.ResourceWaitFact{Since: now, Resource: "cpu", Request: 3900}}
	f.store.native.SeedRun(r)
	for _, age := range []time.Duration{time.Minute, 31 * time.Minute} {
		now = at().Add(age)
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
		if err != nil || !strings.Contains(got.Detail, fmt.Sprintf("Waiting %d min for 3.9 CPU.", int(age/time.Minute))) || strings.Contains(got.Detail, "allocatable") || (got.Advisory != "") != (age > 30*time.Minute) {
			t.Fatal("read did not age retained wait", got, err)
		}
	}
}

func TestResourceWaitRejectsInvalidAndStaleFacts(t *testing.T) {
	for _, mode := range []string{"missing", "zero-time", "negative-request", "unknown-resource", "mismatched-constraint", "unknown-source", "wrong-cause", "passed", "failed", "cancelled", "started"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunQueued)
			r.DisplayReason, r.Advisory = "not enough CPU on any node", "SENTINEL"
			d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"cpu"}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "cpu", Request: 3900}}
			alterResourceWaitFixture(mode, &r, d)
			r.Diagnostic = d
			f.store.native.SeedRun(r)
			get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
			if err != nil || strings.Contains(get.Detail, "Waiting ") || get.Advisory != "" {
				t.Fatal("invalid/stale wait shown", get, err)
			}
			assertNativeDisclosure(t, get)
		})
	}
}

func alterResourceWaitFixture(mode string, r *stateport.Run, d *stepmodel.NativeDiagnostic) {
	switch mode {
	case "missing":
		d.ResourceWait = nil
	case "zero-time":
		d.ResourceWait.Since = time.Time{}
	case "negative-request":
		d.ResourceWait.Request = -1
	case "unknown-resource":
		d.ResourceWait.Resource = "SENTINEL"
	case "mismatched-constraint":
		d.Constraints = []string{"memory"}
	case "unknown-source":
		d.Source = "SENTINEL"
	case "wrong-cause":
		d.Cause = "image"
	case "passed", "failed", "cancelled":
		r.Status = stepmodel.RunStatus(mode)
	case "started":
		r.Status, r.DisplayReason = stepmodel.RunRunning, "running"
	}
}
