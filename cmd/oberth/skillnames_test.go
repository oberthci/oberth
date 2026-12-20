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

func TestRawUnknownToolsUseCommandRefusal(t *testing.T) {
	for _, old := range []string{"status", "wait", "logs", "missing_tool"} {
		t.Run(old, func(t *testing.T) {
			if _, _, ok := findCommand(commands(), []string{"tool", old}); ok {
				t.Fatal("removed tool still dispatches")
			}
			app, out, diagnostic := fixture(t, fake.Bindings())
			code := app.run(t.Context(), []string{"tool", old, `{}`})
			want := "Unknown command tool " + old + " {}."
			if code != 2 || out.Len() != 0 || strings.Count(diagnostic.String(), want) != 1 {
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
	steps, err := f.owner.c.store.Steps(t.Context(), r.ID)
	if err != nil || len(steps) != 1 || len(steps[0].Attempts) != 1 {
		t.Fatal("expected one recorded step and attempt", err)
	}
	failure := &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor, Step: steps[0].Path, Retry: stepmodel.RetryHint{Action: stepmodel.RetryNone}}
	steps[0].Status = stepmodel.StepFailed
	steps[0].Attempts[0].Status = stepmodel.StepFailed
	saveReaderStep(t, serverLogs{f.owner}, r, steps[0])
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
	if nextStepText(view.Next) != "git push oberth HEAD -o oberth.run=1" || !strings.HasSuffix(view.Advisory, "Fix and push with -o oberth.run=1.") {
		t.Fatalf("real failed run needs full-run advice: %q, %q", nextStepText(view.Next), view.Advisory)
	}
	requireFailedRunDisplay(t, view)
	requireFullRunAfterWait(t, f)
	if !strings.Contains(string(skill), "Follow the server's next line") {
		t.Fatalf("skill does not follow the displayed advice %q", view.Advisory)
	}
}

func requireFailedRunDisplay(t *testing.T, view apicontract.RunRecord) {
	t.Helper()
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	display, ok := Display("run_get", data)
	if !ok || !hasAdviceLine(display, "git push oberth HEAD -o oberth.run=1") || strings.Count(strings.Join(strings.Fields(display), " "), view.Advisory) != 1 {
		t.Fatal(display)
	}
}

func requireFullRunAfterWait(t *testing.T, f *heldStatusFixture) {
	t.Helper()
	wait, err := f.svc.PrepareWait(t.Context(), f.caller(), apicontract.WaitArgs{ID: f.run.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := wait(t.Context())
	if err != nil || result.Run == nil {
		t.Fatal(result, err)
	}
	const command = "git push oberth HEAD -o oberth.run=1"
	if got := nextStepText(result.Run.Next); got != command {
		t.Fatalf("wait next=%q want %q", got, command)
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	text, ok := Display("run_wait", data)
	if !ok || strings.Count(text, "next: "+command) != 1 {
		t.Fatal(text)
	}
}
