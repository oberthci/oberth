package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestResumeCLITransportsPodIdentity(t *testing.T) {
	bindings := fake.Bindings()
	app, out, diagnostic := fixture(t, bindings)
	code := app.run(t.Context(), []string{"run", "resume", "12345678", "--step", "build", "--pod-uid", "held-pod-uid", "--hold-generation", "1"})
	h := bindings.RunResume.Handler.(*fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult])
	inputs, _, calls := h.Observed()
	if code != 0 || len(inputs) != 1 || inputs[0].PodUID != "held-pod-uid" || inputs[0].HoldGeneration != 1 || calls != 1 {
		t.Fatal("resume lost native identity", code, inputs, calls, out.String(), diagnostic.String())
	}
}
