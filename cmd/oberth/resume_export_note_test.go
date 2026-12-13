package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestResumeExportNoteIsVisibleWithoutDetailFlag(t *testing.T) {
	b := fake.Bindings()
	const note = `Step "checks": patch secret check unavailable.`
	b.RunResume.Handler = &fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult]{Value: apicontract.ResumeResult{Run: "example-run", Mode: "held", Cycle: 1, Detail: note}}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "resume", "example-run", "--step", "checks", "--pod-uid", "example-pod", "--hold-generation", "1"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	if !strings.Contains(out.String(), "detail: "+note+"\n") {
		t.Fatal("resume hid the export note", out.String())
	}
}

func TestPatchExportBlockerIsVisibleWithoutDetailFlag(t *testing.T) {
	b := fake.Bindings()
	const note = `Step "checks": patch captures secret-bearing source.`
	refusal := publicerr.New(publicerr.InvalidTransition, "patch export unavailable", "Read other parts with oberth run patch <run> --step <step>.", nil)
	refusal.Detail = note
	b.RunPatch.Handler = &fake.Handler[apicontract.RunPatchArgs, apicontract.RunPatch]{Error: refusal}
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "patch", "example-run"}); code != 1 {
		t.Fatal(code, diagnostic.String())
	}
	if out.Len() != 0 || !strings.Contains(diagnostic.String(), note) || !strings.Contains(diagnostic.String(), "--step") {
		t.Fatal("patch hid export blocker", out.String(), diagnostic.String())
	}
}
