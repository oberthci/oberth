package api

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestLiveValidationReusesDeclarationMetadata(t *testing.T) {
	input := apicontract.EventsWaitArgs{}
	if err := validateInput(input); err != nil {
		t.Fatal(err)
	}
	allocations := testing.AllocsPerRun(100, func() {
		if err := requiredFields(reflect.ValueOf(input)); err != nil {
			t.Fatal(err)
		}
	})
	if allocations != 0 {
		t.Fatal("live validation rebuilds field declaration metadata", allocations)
	}
}

func TestCachedValidationChecksEachDecodedValue(t *testing.T) {
	type nested struct {
		Name string `json:"name" required:"true" maxBytes:"4"`
	}
	type input struct {
		Repo   string   `json:"repo" format:"repo"`
		Repos  []string `json:"repos" format:"repos" maxItems:"2"`
		Count  int      `json:"count" min:"1" max:"3"`
		Values []nested `json:"values" minItems:"1"`
	}
	for _, value := range []input{{}, {Repo: "origin/team/repo", Count: 3, Values: []nested{{Name: "ok"}}}} {
		if err := validateInput(value); err != nil {
			t.Fatal("valid declaration refused", value, err)
		}
	}
	for _, value := range []input{
		{Repo: "invalid/path"}, {Repos: []string{"invalid/path"}}, {Repos: []string{"origin/team/a", "origin/team/b", "origin/team/c"}},
		{Count: -1}, {Count: 4}, {Values: []nested{}}, {Values: []nested{{}}}, {Values: []nested{{Name: "12345"}}},
	} {
		if err := validateInput(value); err == nil {
			t.Fatal("cached validation reused a previous value", value)
		}
	}
}
