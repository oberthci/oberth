package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestCancelSupersedingPushCLI(t *testing.T) {
	b := fake.Bindings()
	h := &fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt]{Value: apicontract.Receipt{ID: "12345678"}}
	b.RunCancel.Handler = h
	app, out, diagnostic := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "cancel", "12345678", "--superseded-by", "abcdef12"}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	inputs, _, calls := h.Observed()
	if calls != 1 || len(inputs) != 1 {
		t.Fatal("cancel not dispatched", inputs, calls)
	}
	if inputs[0].ID != "12345678" || inputs[0].SupersededBy != "abcdef12" {
		t.Fatal("superseding run lost", inputs)
	}
}
