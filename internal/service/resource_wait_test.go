package service_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"k8s.io/apimachinery/pkg/api/resource"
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
		{"memory", "memory", "4.0 GiB", "16.0 GiB", 4 << 30, 16 << 30},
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
	f.c.ResourceAllocatable = func() (int64, int64) {
		if resource.kind == "cpu" {
			return resource.capacity, 0
		}
		return 0, resource.capacity
	}
	f.restart(t)
	r := f.seed(stepmodel.RunQueued)
	r.DisplayReason = "not enough " + resource.name + " on any node"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{resource.kind}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-tc.age), Resource: resource.kind, Request: resource.request}}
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
		advisory = "Lower the " + resource.name + " request in YAML to typical use if appropriate."
	}
	for _, v := range []apicontract.RunRecord{list.Runs[0], get} {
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
	if !reflect.DeepEqual(after.Diagnostic, r.Diagnostic) || after.Detail != r.Detail {
		t.Fatal("read persisted elapsed text", after)
	}
}

func requireResourceWaitRead(t *testing.T, v apicontract.RunRecord, want, advisory string) {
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
	for _, mode := range []string{"missing", "zero-time", "negative-request", "unknown-resource", "mismatched-constraint", "unknown-source", "wrong-cause", "passed", "failed", "cancelled", "cancelled-with-queued-step", "started"} {
		t.Run(mode, func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunQueued)
			r.DisplayReason = "not enough CPU on any node"
			d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"cpu"}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "cpu", Request: 3900}}
			alterResourceWaitFixture(mode, &r, d)
			r.Diagnostic = d
			f.store.native.SeedRun(r)
			if mode == "cancelled-with-queued-step" {
				f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepQueued, DisplayReason: "not enough CPU on any node", Diagnostic: d}})
			}
			get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
			wantAdvice := ""
			if mode == "failed" {
				wantAdvice = "Fix locally; push with -o oberth.resume=1 to try failed steps. Assisted; finish with a full unassisted run."
			}
			if err != nil || strings.Contains(get.Detail, "Waiting ") || get.Advisory != wantAdvice {
				t.Fatal("invalid/stale wait shown", get, err)
			}
			for _, step := range get.Steps {
				if strings.Contains(step.Detail, "Waiting ") {
					t.Fatal("finished run aged a queued step", step)
				}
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
	case "cancelled-with-queued-step":
		r.Status, r.DisplayReason = stepmodel.RunCancelled, "cancelled"
		d.ResourceWait.Since = at().Add(-5 * time.Hour)
	case "started":
		r.Status, r.DisplayReason = stepmodel.RunRunning, "running"
	}
}

func TestResourceWaitRoundsMemoryQuantities(t *testing.T) {
	for _, tc := range []struct{ quantity, want string }{
		{"16323456Ki", "15.6 GiB"}, {"4G", "3.7 GiB"}, {"500M", "476.8 MiB"},
		{"1Gi", "1.0 GiB"}, {"1023Mi", "1023.0 MiB"},
	} {
		t.Run(tc.quantity, func(t *testing.T) {
			q := resource.MustParse(tc.quantity)
			checkResourceWaitRead(t, waitReadResource{"memory", "memory", tc.want, tc.want, q.Value(), q.Value()}, waitReadAge{time.Hour, "1 h", true})
		})
	}
}

func TestResourceWaitAdvisoryNamesBothConstraints(t *testing.T) {
	for _, age := range []time.Duration{30 * time.Minute, 30*time.Minute + time.Nanosecond} {
		t.Run(age.String(), func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunQueued)
			r.DisplayReason = "not enough CPU on any node"
			r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"cpu", "memory"}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-age), Resource: "cpu", Request: 3900}}
			f.store.native.SeedRun(r)
			list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
			if err != nil || len(list.Runs) != 1 {
				t.Fatal(list, err)
			}
			get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if age > 30*time.Minute {
				want = "Lower the CPU and memory requests in YAML to typical use if appropriate."
			}
			for _, v := range []apicontract.RunRecord{list.Runs[0], get} {
				if v.Advisory != want {
					t.Fatalf("advisory = %q; want %q", v.Advisory, want)
				}
			}
			requireResourceWaitUnchanged(t, f, r)
		})
	}
}

func TestResourceWaitCapacityChangesOnlyTheView(t *testing.T) {
	f := setup(t)
	cpu, memory, calls := int64(10500), int64(16<<30), 0
	f.c.ResourceAllocatable = func() (int64, int64) { calls++; return cpu, memory }
	f.restart(t)
	r := f.seed(stepmodel.RunQueued)
	r.DisplayReason = "not enough CPU on any node"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"cpu"}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "cpu", Request: 3900}}
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepQueued, DisplayReason: r.DisplayReason, Diagnostic: r.Diagnostic}})
	for _, capacity := range []int64{10500, 8000, 0, -1} {
		cpu = capacity
		before := calls
		list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
		if err != nil || len(list.Runs) != 1 {
			t.Fatal(list, err)
		}
		get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		if calls-before != 2 {
			t.Fatal("capacity not sampled once per view", calls-before)
		}
		requireResourceWaitCapacityDetail(t, capacity, list.Runs[0].Detail, get.Detail, get.Steps[0].Detail)
		requireResourceWaitUnchanged(t, f, r)
		body, err := json.Marshal(get.RunSummary)
		if err != nil || strings.Contains(string(body), `"advisory"`) || strings.Contains(string(body), `"allocatable"`) {
			t.Fatal("view fields entered durable summary", string(body), err)
		}
	}
	r.Status, r.DisplayReason = stepmodel.RunRunning, "running"
	r.Diagnostic = nil
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, nil)
	before := calls
	if _, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID}); err != nil || calls != before {
		t.Fatal("non-wait read used capacity", err, calls-before)
	}
}

func requireResourceWaitCapacityDetail(t *testing.T, capacity int64, details ...string) {
	t.Helper()
	want := "Waiting 1 h for 3.9 CPU."
	if capacity > 0 {
		want = fmt.Sprintf("Waiting 1 h for 3.9 CPU; an observed node has %g allocatable.", float64(capacity)/1000)
	}
	for _, detail := range details {
		if !strings.Contains(detail, want) {
			t.Fatalf("capacity did not update: %q; want %q", detail, want)
		}
	}
}
