package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestCLIInteractionRunNextRefusesWithoutTerminal(t *testing.T) {
	b := fake.Bindings()
	app, _, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "next", strings.Repeat("a", 32)}); code == 0 || !strings.Contains(diagnostic.String(), "interactive terminal") {
		t.Fatal(code, diagnostic.String())
	}
	h := b.RunNext.Handler.(*fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision])
	if inputs, _, calls := h.Observed(); len(inputs) != 0 || calls != 0 {
		t.Fatal("nonterminal requested input", inputs, calls)
	}
}
