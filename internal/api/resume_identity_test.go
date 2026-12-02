package api_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestResumeTransportsPodIdentity(t *testing.T) {
	f := setup(t, nil)
	assertSuccess(t, rpc(f, "run_resume", map[string]any{"id": "12345678", "step": "build", "pod_uid": "held-pod-uid", "hold_generation": 1}))
	h := f.bindings.RunResume.Handler.(*fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult])
	inputs, _, calls := h.Observed()
	if len(inputs) != 1 || inputs[0].PodUID != "held-pod-uid" || inputs[0].HoldGeneration != 1 || calls != 1 {
		t.Fatal("resume lost native identity", inputs, calls)
	}
}
