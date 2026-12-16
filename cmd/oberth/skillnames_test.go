package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRawRemovedToolsNameReplacement(t *testing.T) {
	for old, replacement := range map[string]string{"status": "commit_status", "wait": "commit_wait", "logs": "run_logs"} {
		t.Run(old, func(t *testing.T) {
			if _, _, ok := findCommand(commands(), []string{"tool", old}); ok {
				t.Fatal("removed tool still dispatches")
			}
			app, out, diagnostic := fixture(t, fake.Bindings())
			code := app.run(t.Context(), []string{"tool", old, `{}`})
			want := "Tool " + old + " was removed; use " + replacement + "."
			if code != 2 || out.Len() != 0 || strings.Count(diagnostic.String(), want) != 1 || strings.Contains(diagnostic.String(), "Unknown command") {
				t.Fatal(code, out.String(), diagnostic.String())
			}
		})
	}
}
func TestTerminalRetryNextReachesSkillAndDisplay(t *testing.T) {
	skill, err := os.ReadFile("../../internal/api/skills/oberth-ci/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	f := newHeldStatusFixture(t)
	r := f.run
	failure := &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: "build", Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}
	if err := f.owner.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed, Failure: failure}); err != nil {
		t.Fatal(err)
	}
	call, err := f.svc.PrepareRunGet(t.Context(), f.caller(), apicontract.RunGetArgs{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	view, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(nextStepText(view.Next), "# run_resume "+r.ID) {
		t.Fatalf("real failed run lost terminal retry offer: %q", view.Next)
	}
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	display, ok := Display("run_get", data)
	if !ok || strings.Count(display, "next: "+nextStepText(view.Next)) != 1 {
		t.Fatal(display)
	}
	if !strings.Contains(string(skill), "only when the next line names run_resume") {
		t.Fatalf("displayed advice %q cannot select terminal retry reference", view.Next)
	}
}
