package api_test

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestUnarmedReasonsAreDeclaredAndTransported(t *testing.T) {
	step := model.UnarmedStep{Step: "verify-immutability", Name: "verify-immutability", Reason: "not armed: retries on failure"}
	run := apicontract.RunRecord{UnarmedSteps: []model.UnarmedStep{step}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: run}
	})
	w := request(f, "GET", "/api/runs/12345678?view=dashboard", nil)
	assertSuccess(t, w)
	var shown apicontract.RunRecord
	if err := json.Unmarshal(w.Body.Bytes(), &shown); err != nil || len(shown.UnarmedSteps) != 1 || shown.UnarmedSteps[0] != step {
		t.Fatal(w.Body.String(), err)
	}
	r, err := api.Builtin(fake.Bindings())
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, tool := range listTools(t, r, admin()) {
		properties := tool.OutputSchema["properties"].(apicontract.Schema)
		switch tool.Name {
		case "run_get", "run_wait", "commit_wait":
			if properties["unarmed_steps"] == nil {
				t.Fatalf("%s omits unarmed_steps", tool.Name)
			}
			count++
		case "run_hold_list":
			holds := properties["holds"].(apicontract.Schema)["items"].(apicontract.Schema)["properties"].(apicontract.Schema)
			if holds["reason"] == nil || holds["actionable"] == nil {
				t.Fatal("hold diagnostics undeclared", holds)
			}
			count++
		}
	}
	if count != 4 {
		t.Fatalf("checked %d of 4 surfaces", count)
	}
}
