package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestVolumeWaitSurvivesRunningProgressAndPublicReads(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	const reason = "small: CPU 4>2 allocatable"
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"volume", "cpu"}, VolumeCapacity: []stepmodel.VolumeCapacity{{Node: "small", Resource: "cpu", Request: "4", Allocatable: "2"}}}
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepQueued, DisplayReason: reason, Detail: "opaque-SENTINEL", Diagnostic: d}
	_, r.DisplayReason = stepmodel.Progress(r.Status, "", []stepmodel.RunStep{step}, "")
	r.Detail, r.Diagnostic = step.Detail, d.Clone()
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || len(got.Steps) != 1 {
		t.Fatal(err, len(got.Steps))
	}
	meta := service.NativeLogMeta(step, logcontract.Meta{})
	projected := service.NativeLogMeta(got.Steps[0], logcontract.Meta{})
	if projected.Reason != reason || projected.Detail != meta.Detail {
		t.Fatal("log projection lost the verified pin", projected)
	}
	if got.DisplayReason != reason || got.Steps[0].DisplayReason != reason || meta.Reason != reason {
		t.Fatal("volume wait lost", got.DisplayReason, got.Steps[0].DisplayReason, meta.Reason)
	}
	assertVolumeWaitDetail(t, got.Detail, got.Steps[0].Detail, meta.Detail)
	d.VolumeCapacity[0].Node = "small\nprivate-SENTINEL"
	if meta := service.NativeLogMeta(step, logcontract.Meta{}); meta.Reason != "" || strings.Contains(meta.Detail, "SENTINEL") {
		t.Fatal("unverified volume data disclosed", meta)
	}
	if r.Diagnostic.VolumeCapacity[0].Node != "small" {
		t.Fatal("cloned wait aliases node facts")
	}
}

func assertVolumeWaitDetail(t *testing.T, details ...string) {
	t.Helper()
	for _, detail := range details {
		if !strings.Contains(detail, "Volume pinned to node small: cpu request 4 exceeds allocatable 2.") || strings.Contains(detail, "SENTINEL") {
			t.Fatal(detail)
		}
	}
}

func TestBoundVolumeRefusalPublicReadsAndLogs(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	const reason = "volumes bound to different nodes"
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", BoundVolumes: []stepmodel.BoundVolume{{Name: "work-volume", Nodes: []string{"small"}}, {Name: "cache-volume", Nodes: []string{"large"}}}}
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, DisplayReason: reason, Detail: "opaque-SENTINEL", FailureClass: stepmodel.FailureInfrastructure, Diagnostic: d}
	r.DisplayReason, r.Detail, r.Diagnostic = reason, step.Detail, d.Clone()
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || len(got.Steps) != 1 {
		t.Fatal(err, got)
	}
	log := service.NativeLogMeta(got.Steps[0], logcontract.Meta{})
	assertBoundVolumeDetails(t, got.Detail, got.Steps[0].Detail, log.Detail)
	if got.DisplayReason != reason || got.Steps[0].DisplayReason != reason || log.Reason != reason {
		t.Fatal("refusal lost", got, log)
	}
	got.Diagnostic.BoundVolumes[0].Nodes[0] = "changed"
	if r.Diagnostic.BoundVolumes[0].Nodes[0] != "small" {
		t.Fatal("aliased bound nodes")
	}
	d.BoundVolumes[0].Name = "volume\nprivate-SENTINEL"
	if meta := service.NativeLogMeta(step, logcontract.Meta{}); meta.Reason != "" || strings.Contains(meta.Detail, "SENTINEL") {
		t.Fatal("invalid name disclosed", meta)
	}
}

func assertBoundVolumeDetails(t *testing.T, details ...string) {
	t.Helper()
	for _, detail := range details {
		for _, want := range []string{"work-volume", "cache-volume", "small", "large"} {
			if !strings.Contains(detail, want) {
				t.Fatal("bound volume evidence missing", detail)
			}
		}
		if strings.Contains(detail, "SENTINEL") {
			t.Fatal("opaque detail disclosed", detail)
		}
	}
}

const busyVolumeReason = "small: CPU 4<10 allocatable"

func TestBusyVolumeWaitSurvivesRunningProgressAndPublicReads(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunRunning, stepmodel.RunFailed} {
		t.Run(string(status), func(t *testing.T) {
			get, list, log := readBusyVolumeWait(t, status)
			for _, value := range []string{get.DisplayReason, list.DisplayReason, get.Steps[0].DisplayReason, log.Reason} {
				if value != busyVolumeReason {
					t.Fatal("busy pin lost", value)
				}
			}
			for _, detail := range []string{get.Detail, list.Detail, get.Steps[0].Detail, log.Detail} {
				if !strings.Contains(detail, "Volume pinned to node small: cpu request 4 is below allocatable 10.") || strings.Contains(detail, "SENTINEL") {
					t.Fatal(detail)
				}
			}
			assertBusyVolumeResourceWait(t, status == stepmodel.RunRunning, get, list)
		})
	}
}

// One hour after Pod creation: a live run keeps the wait age and the advisory; a terminal run has neither.
func readBusyVolumeWait(t *testing.T, status stepmodel.RunStatus) (apicontract.RunRecord, apicontract.RunRecord, logcontract.Meta) {
	t.Helper()
	f := setup(t)
	r := f.seed(status)
	wait := &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "cpu", Request: 4000}
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"volume", "cpu"}, VolumeCapacity: []stepmodel.VolumeCapacity{{Node: "small", Resource: "cpu", Request: "4", Allocatable: "10"}}, ResourceWait: wait}
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepQueued, DisplayReason: busyVolumeReason, Detail: "opaque-SENTINEL", Diagnostic: d}
	_, r.DisplayReason = stepmodel.Progress(r.Status, "", []stepmodel.RunStep{step}, "")
	if status == stepmodel.RunFailed {
		step.Status, r.DisplayReason = stepmodel.StepFailed, busyVolumeReason
	}
	r.Detail, r.Diagnostic = step.Detail, d.Clone()
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || len(get.Steps) != 1 {
		t.Fatal(err, get)
	}
	list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil || len(list.Runs) != 1 {
		t.Fatal(err, list)
	}
	return get, list.Runs[0], service.NativeLogMeta(get.Steps[0], logcontract.Meta{})
}

func assertBusyVolumeResourceWait(t *testing.T, live bool, get, list apicontract.RunRecord) {
	t.Helper()
	for _, detail := range []string{get.Detail, list.Detail, get.Steps[0].Detail} {
		if strings.Contains(detail, "Waiting 1 h for 4 CPU.") != live {
			t.Fatal("wait age", live, detail)
		}
	}
	for _, advisory := range []string{get.Advisory, list.Advisory} {
		if (advisory == "Lower the CPU request in YAML to typical use if appropriate.") != live {
			t.Fatal("advisory", live, advisory)
		}
	}
}

func TestLongPinnedMemoryWaitKeepsResourceAgeAndAdvisory(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	const node = "node-with-a-long-descriptive-host-name"
	d := &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"volume", "memory"}, VolumeCapacity: []stepmodel.VolumeCapacity{{Node: node, Resource: "memory", Request: "8Gi", Allocatable: "8769Mi"}}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "memory", Request: 8 << 30}}
	reason, _ := stepmodel.VolumeWait(d)
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepQueued, DisplayReason: reason, Diagnostic: d}
	r.DisplayReason, r.Diagnostic = reason, d.Clone()
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{step})
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil || len(list.Runs) != 1 {
		t.Fatal(err, list)
	}
	for _, view := range []apicontract.RunRecord{get, list.Runs[0]} {
		if view.DisplayReason != "volume node memory busy" || !strings.Contains(view.Detail, "Waiting 1 h for 8.0 GiB memory.") || view.Advisory == "" {
			t.Fatal("temporary pin lost waiting advice", view.DisplayReason, view.Detail, view.Advisory)
		}
	}
	log := service.NativeLogMeta(get.Steps[0], logcontract.Meta{})
	if log.Reason != reason || !strings.Contains(log.Detail, node) {
		t.Fatal(log)
	}
}
