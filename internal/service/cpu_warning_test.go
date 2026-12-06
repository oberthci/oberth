package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCPUAdvisoryReachesRunGet(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	finding := admissioncontract.Finding{Advisory: true, Code: "cpu_request", Path: "build", Reason: "CPU request exceeds typical use", Remedy: "CPU request 1000m; typical use 80m"}
	r.Findings = []admissioncontract.Finding{finding}
	f.store.native.SeedRun(r)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || len(got.Findings) != 1 || got.Findings[0] != finding {
		t.Fatal(got, err)
	}
	got.Findings[0].Reason = "caller mutation"
	again, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil || again.Findings[0] != finding {
		t.Fatal("caller changed durable advisory", again, err)
	}
}

func TestCPUAdvisoryAndSchedulingAdviceSurviveTogether(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunQueued)
	r.DisplayReason = "not enough CPU on any node"
	r.Diagnostic = &stepmodel.NativeDiagnostic{Source: "pod", Cause: "node", Constraints: []string{"cpu"}, ResourceWait: &stepmodel.ResourceWaitFact{Since: at().Add(-time.Hour), Resource: "cpu", Request: 1000}}
	finding := admissioncontract.Finding{Advisory: true, Code: "cpu_request", Path: "build", Reason: "CPU request exceeds typical use", Remedy: "CPU request 1000m; typical use 80m. Lower the CPU request in YAML to typical use if appropriate."}
	r.Findings = []admissioncontract.Finding{finding}
	f.store.native.SeedRun(r)
	get, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(get.Findings) != 1 || get.Findings[0] != finding {
		t.Fatal("run_get lost the CPU finding", get)
	}
	list, err := f.s.RunList(t.Context(), caller(), viewQuery{})
	if err != nil || len(list.Runs) != 1 {
		t.Fatal(list, err)
	}
	for _, record := range []apicontract.RunRecord{get, list.Runs[0]} {
		if record.Advisory != "Lower the CPU request in YAML to typical use if appropriate." || record.Status != stepmodel.RunQueued || record.DisplayReason != r.DisplayReason {
			t.Fatal("combined advice changed or lost", record)
		}
	}
}
