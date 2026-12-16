package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCLINextSeparatesCommandAndRemark(t *testing.T) {
	for _, tc := range []struct{ next, want string }{
		{"git push oberth HEAD # run_resume 12345678; ~1/3 steps", "next: git push oberth HEAD -o oberth.resume=1\n(runs about 1 of 3 steps again)\n"},
		{"git push oberth HEAD # run_resume 12345678", "next: git push oberth HEAD -o oberth.resume=1\n"},
		{"oberth run patch 12345678 #commit; push -o oberth.run=1", "next: oberth run patch 12345678\nthen commit it and push with -o oberth.run=1\n"},
		{"oberth log 12345678 test # 4m left to pick up", "next: oberth log 12345678 test\n4m left to pick up\n"},
		{"oberth run get 12345678 # newer run", "next: oberth run get 12345678\nnewer run\n"},
		{"oberth run wait 12345678", "next: oberth run wait 12345678\n"},
		{"oberth log 12345678 'build#1'", "next: oberth log 12345678 'build#1'\n"},
		{"oberth log 12345678 'build #1'", "next: oberth log 12345678 'build #1'\n"},
		{"oberth log 12345678 'build #1' # 4m left to pick up", "next: oberth log 12345678 'build #1'\n4m left to pick up\n"},
		{"", ""},
	} {
		t.Run(tc.next, func(t *testing.T) {
			var out bytes.Buffer
			if err := renderNext(&out, nextStepText(nextFixture(tc.next))); err != nil || out.String() != tc.want {
				t.Fatal(out.String(), err)
			}
		})
	}
}

func TestCLINextKeepsJSONAndMCPAdviceUnchanged(t *testing.T) {
	const next = "git push oberth HEAD # run_resume 12345678; ~1/3 steps"
	run := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunFailed, Next: nextFixture(next)}}
	for _, jsonOutput := range []bool{false, true} {
		b := fake.Bindings()
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
		app, out, diagnostic := fixture(t, b)
		args := []string{"run", "get", run.ID}
		if jsonOutput {
			args = append(args, "--json")
		}
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(code, diagnostic.String())
		}
		if jsonOutput {
			var got apicontract.RunRecord
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || nextStepText(got.Next) != next {
				t.Fatal(out.String(), err)
			}
		} else if !strings.Contains(out.String(), "next: git push oberth HEAD -o oberth.resume=1\n(runs about 1 of 3 steps again)\n") {
			t.Fatal(out.String())
		}
	}
	raw, _ := json.Marshal(run)
	display, ok := Display("run_get", raw)
	if !ok || !strings.Contains(display, "next: "+next+"\n") || strings.Contains(display, "(runs about") {
		t.Fatal(display)
	}
}

func TestNextRefusalWithoutToolsKeepsPrintedRemedy(t *testing.T) {
	var out, diagnostic bytes.Buffer
	a := application{out: &out, diagnostic: &diagnostic}
	data, err := apicontract.RemedyMessages(json.RawMessage(`{"code":"forbidden","reason":"Access refused.","context":["Ask an operator to grant access."]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.renderRefusal(data, commonOptions{}); err != nil {
		t.Fatal(err)
	}
	if diagnostic.String() != "Access refused.\nAsk an operator to grant access.\n" {
		t.Fatal(diagnostic.String())
	}
}

func TestNextFieldsKeepGenericCLIText(t *testing.T) {
	claim := stepmodel.NextCall("issue_get", map[string]any{"id": 1})
	claim.Message = "claim #1 ends in 5m; push to keep"
	data, err := json.Marshal(map[string]any{"first_command": nextFixture("oberth log 12345678 build"), "next": claim, "next_command": nextFixture("oberth run rerun 12345678")})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := (application{out: &out}).render(data, false, commonOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "first command:\noberth log 12345678 build\nnext: claim #1 ends in 5m; push to keep\nnext command:\noberth run rerun 12345678\n"
	if out.String() != want {
		t.Fatal(out.String())
	}
}
