package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestCLIInteractionRunNextAnswersWithoutTerminal(t *testing.T) {
	b := fake.Bindings()
	app, out, diagnostic := fixture(t, b)
	app.in = strings.NewReader("do not read stdin")
	if code := app.run(t.Context(), []string{"run", "next", strings.Repeat("a", 32), "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var got apicontract.RunDecision
	if json.Unmarshal(out.Bytes(), &got) != nil || got.Decision != "fresh_run" || nextStepText(got.NextCommand) != "oberth run rerun "+strings.Repeat("a", 32) || diagnostic.Len() != 0 {
		t.Fatal(out.String(), diagnostic.String())
	}
	h := b.RunNext.Handler.(*fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision])
	if inputs, _, calls := h.Observed(); len(inputs) != 2 || calls != 2 {
		t.Fatal(inputs, calls)
	}
	if _, _, calls := b.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt]).Observed(); calls != 0 {
		t.Fatal("advice submitted CI")
	}
}
