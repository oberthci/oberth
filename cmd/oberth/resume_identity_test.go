package main

import (
	"os"
	"regexp"
	"strings"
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

func TestPublishedLiveResumeCommandBindsPodIdentity(t *testing.T) {
	guide, err := os.ReadFile("../../agent/skills/oberth/references/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile("`oberth (run resume [^`]+)`").FindStringSubmatch(string(guide))
	if len(match) != 2 {
		t.Fatal("fallback guide has no live resume command")
	}
	command := strings.NewReplacer("<run>", "12345678", "<step>", "build", "<pod>", "held-pod-uid", "<generation>", "1").Replace(match[1])
	bindings := fake.Bindings()
	app, out, diagnostic := fixture(t, bindings)
	code := app.run(t.Context(), strings.Fields(command))
	h := bindings.RunResume.Handler.(*fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult])
	inputs, _, calls := h.Observed()
	if code != 0 || len(inputs) != 1 || inputs[0].PodUID != "held-pod-uid" || inputs[0].HoldGeneration != 1 || inputs[0].Step != "build" || calls != 1 {
		t.Fatal("published live resume lost current hold identity", command, code, inputs, out.String(), diagnostic.String())
	}
}
