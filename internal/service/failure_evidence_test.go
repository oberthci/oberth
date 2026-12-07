package service_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestFailureEvidenceReachesAuthorizedRunReaders(t *testing.T) {
	for _, reader := range []actor.Actor{caller(), admin()} {
		f := setup(t)
		r := f.seed(stepmodel.RunFailed)
		r.Origin.WorkflowUID = "own-workflow"
		d := &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", WorkflowUID: "own-workflow", Evidence: "Container: main OOMKilled memory cgroup exceeded\nPod event: OOMKilling memory limit reached"}
		r.Diagnostic = d
		f.store.native.SeedRun(r)
		f.store.native.SeedSteps(r.ID, []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed, DisplayReason: "out of memory", Diagnostic: d}})
		get, err := f.s.RunGet(t.Context(), reader, viewQuery{ID: r.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, detail := range []string{get.Detail, get.Steps[0].Detail} {
			if !strings.Contains(detail, "Failure evidence:\n"+d.Evidence) {
				t.Fatal("run detail lost captured evidence", detail)
			}
		}
		if d.Evidence == "" {
			t.Fatal("view mutated stored diagnostic")
		}
	}
}

func TestFailureEvidenceStaysInsideRunScope(t *testing.T) {
	f := setup(t)
	hidden := f.seed(stepmodel.RunFailed)
	hidden.ID, hidden.Repo = strings.Repeat("b", 32), "private/team/hidden"
	hidden.Diagnostic = &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", Evidence: "private failure evidence"}
	f.store.native.SeedRepository(stateport.Repository{Upstream: "private", Name: "hidden", Canonical: hidden.Repo})
	f.store.native.SeedRun(hidden)
	_, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: hidden.ID})
	requireCode(t, err, publicerr.NotFound)
	shown, err := f.s.RunGet(t.Context(), admin(), viewQuery{ID: hidden.ID})
	if err != nil || !strings.Contains(shown.Detail, "private failure evidence") {
		t.Fatal(shown, err)
	}
}

func TestFailureEvidenceLeavesLogMetadataUnchanged(t *testing.T) {
	step := stepmodel.RunStep{DisplayReason: "out of memory", Diagnostic: &stepmodel.NativeDiagnostic{Cause: "oom", Source: "pod", Evidence: "captured failure evidence"}}
	before := service.NativeLogMeta(step, logcontract.Meta{})
	step.Diagnostic.Evidence = ""
	after := service.NativeLogMeta(step, logcontract.Meta{})
	if !reflect.DeepEqual(before, after) || strings.Contains(before.Detail, "captured failure evidence") {
		t.Fatal("run evidence changed log metadata", before, after)
	}
}
