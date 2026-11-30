package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type evictionDetailCase struct{ cause, reason, name, limit, detail, remedy string }

func TestEvictionDetailReachesUplink(t *testing.T) {
	t.Parallel()
	for _, reader := range []actor.Actor{caller(), admin()} {
		for _, tc := range []evictionDetailCase{
			{"emptydir_limit", "Scratch volume full", "root-scratch", "6553Mi", "Volume root-scratch exceeded sizeLimit 6553Mi.", "Raise its sizeLimit in the pipeline YAML, or write less to it."},
			{"platform_volume_limit", "Platform volume full", "oberth-hold-state", "1Mi", "Platform volume oberth-hold-state exceeded sizeLimit 1Mi.", "Ask an operator to check the platform volume limit and usage."},
			{"container_storage_limit", "Container ephemeral storage limit", "compile", "2Gi", "Container compile exceeded ephemeral-storage limit 2Gi.", "Raise its ephemeral-storage limit in the pipeline YAML, or write less to disk."},
			{"pod_storage_limit", "Pod ephemeral storage limit", "", "3Gi", "Pod exceeded the total container ephemeral-storage limit 3Gi.", "Raise container ephemeral-storage limits in the pipeline YAML, or write less to disk."},
			{"memory_pressure", "node memory pressure", "", "", "The Pod was evicted under node memory pressure.", "Ask an operator to free node memory or move the workload."},
			{"disk_pressure", "node disk pressure", "", "", "The Pod was evicted under node disk pressure.", "Ask an operator to free node disk space or move the workload."},
			{"pid_pressure", "node process pressure", "", "", "The Pod was evicted under node process pressure.", "Ask an operator to reduce node process use or move the workload."},
			{"eviction_other", "Pod evicted", "", "", "Pod was evicted.", "Inspect the pipeline's resource limits and ask an operator to check node health."},
		} {
			t.Run(reader.Identity+tc.cause, func(t *testing.T) { checkEvictionPublic(t, reader, tc) })
		}
	}
}

func checkEvictionPublic(t *testing.T, reader actor.Actor, tc evictionDetailCase) {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	d := &stepmodel.NativeDiagnostic{Cause: tc.cause, Source: "pod", ResourceName: tc.name, ResourceLimit: tc.limit}
	if strings.HasSuffix(tc.cause, "_pressure") {
		d.Source, d.TransitionAt = "node", new(time.Unix(1, 0))
	}
	r.DisplayReason, r.Diagnostic, r.Detail = tc.reason, d, "SENTINEL"
	f.store.native.SeedRun(r)
	f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: tc.reason, Diagnostic: d, Detail: "SENTINEL"}})
	get, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	wait, err := f.s.RunWait(t.Context(), reader, viewQuery{ID: r.ID}, time.Second)
	if err != nil || wait.Run == nil {
		t.Fatal(err)
	}
	for _, step := range []stepmodel.RunStep{get.Steps[0], wait.Run.Steps[0]} {
		if d.TransitionAt != nil && !strings.Contains(step.Detail, "\nReported at 1970-01-01T00:00:01Z.") {
			t.Fatal("pressure bound fixture lost the trailing report time", step.Detail)
		}
		requireEvictionDetail(t, step, tc)
	}
	if !strings.HasPrefix(get.Detail, tc.detail) {
		t.Fatal("run detail lost eviction", get.Detail)
	}
	meta := service.NativeLogMeta(get.Steps[0], logcontract.Meta{})
	if meta.Reason != tc.reason || !strings.HasPrefix(meta.Detail, tc.detail) {
		t.Fatal("log metadata lost eviction", meta)
	}
	assertNativeDisclosure(t, get)
}

func requireEvictionDetail(t *testing.T, step stepmodel.RunStep, tc evictionDetailCase) {
	t.Helper()
	if step.DisplayReason != tc.reason || !strings.HasPrefix(step.Detail, tc.detail) || step.Diagnostic == nil {
		t.Fatalf("uplink lost eviction: %+v", step)
	}
	if step.Diagnostic.Cause != tc.cause || step.Diagnostic.ResourceName != tc.name || step.Diagnostic.ResourceLimit != tc.limit {
		t.Fatal("uplink lost eviction values", step.Diagnostic)
	}
	if !strings.Contains(step.Detail, tc.remedy) {
		t.Fatal("eviction remedy missing", step.Detail)
	}
	remedyLine := ""
	for _, line := range strings.Split(step.Detail, "\n") {
		if strings.Contains(line, tc.remedy) {
			remedyLine = line
		}
	}
	if len(step.DisplayReason) > 40 || len(remedyLine) > 120 {
		t.Fatal("eviction message bound exceeded", step)
	}
}

func TestEvictionDetailRejectsGarbledRetainedValues(t *testing.T) {
	t.Parallel()
	for _, d := range []*stepmodel.NativeDiagnostic{
		{Cause: "emptydir_limit", Source: "pod", ResourceName: "SENTINEL/secret", ResourceLimit: "512Mi"},
		{Cause: "platform_volume_limit", Source: "pod", ResourceName: "oberth-SENTINEL/secret", ResourceLimit: "1Mi"},
		{Cause: "container_storage_limit", Source: "pod", ResourceName: "main", ResourceLimit: "SENTINEL"},
		{Cause: "pod_storage_limit", Source: "pod", ResourceName: "SENTINEL", ResourceLimit: "1Gi"},
		{Cause: "emptydir_limit", Source: "pod", ResourceName: strings.Repeat("a", 64), ResourceLimit: "512Mi"},
		{Cause: "emptydir_limit", Source: "pod", ResourceName: "scratch", ResourceLimit: "512Mi\nSENTINEL"},
		{Cause: "eviction_other", Source: "pod", ResourceName: "SENTINEL", ResourceLimit: "SENTINEL"},
	} {
		meta := service.NativeLogMeta(stepmodel.RunStep{Diagnostic: d, Detail: "SENTINEL"}, logcontract.Meta{})
		if !strings.HasPrefix(meta.Detail, "Pod was evicted.") || strings.Contains(meta.Detail, "SENTINEL") {
			t.Fatal("unsafe eviction values disclosed", meta)
		}
	}
}
