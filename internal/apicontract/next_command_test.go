package apicontract

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextCommandUsesCallerTable(t *testing.T) {
	type input struct {
		ID    string `json:"id" position:"1"`
		Until string `json:"until"`
	}
	next := stepmodel.NextCall("run_wait", map[string]any{"id": "12345678", "until": "held"})
	definitions := []Definition{{Metadata: Metadata{Name: "run_wait", Command: "run wait"}, InputType: reflect.TypeFor[input]()}}
	if got := CommandForm(next, definitions); got != "oberth run wait 12345678 --until held" {
		t.Fatal(got)
	}
	definitions[0].Command = "observe run"
	if got := CommandForm(next, definitions); got != "oberth observe run 12345678 --until held" {
		t.Fatal("server or renderer owns a second command table", got)
	}
}

func TestNextCommandPreservesQuotesAndBounds(t *testing.T) {
	definitions := Definitions(Bindings{})
	next := stepmodel.NextCall("run_logs", map[string]any{"id": "12345678", "step": "build #1"})
	next.Message = "4m left to pick up"
	if got := CommandForm(next, definitions); got != "oberth log 12345678 'build #1' # 4m left to pick up" {
		t.Fatal(got)
	}
	for _, step := range []string{"--help", "bad\nstep"} {
		next.Arguments["step"] = step
		if got := CommandForm(next, definitions); got != "oberth log 12345678" {
			t.Fatal(got)
		}
	}
}

func TestRemedyMessagesWithoutToolsRestoreProse(t *testing.T) {
	data, err := RemedyMessages(json.RawMessage(`{"code":"forbidden","reason":"Access refused.","context":["Ask an operator to grant access.","Required context."]}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Remedy  string
		Context []string
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Remedy != "Ask an operator to grant access." || !reflect.DeepEqual(got.Context, []string{"Required context."}) {
		t.Fatal(string(data))
	}
}

func TestRemedyMessagesPreserveFieldOrder(t *testing.T) {
	data := json.RawMessage(`{"exit_code":1,"stdout":"inspection output","stderr":"inspection diagnostic","truncated":false,"remedy":{"name":"run_get","arguments":{"id":"12345678"},"message":"Repair the generated output."}}`)
	got, err := RemedyMessages(data)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"exit_code":1,"stdout":"inspection output","stderr":"inspection diagnostic","truncated":false,"remedy":"Repair the generated output."}`
	if string(got) != want {
		t.Fatal(string(got))
	}
}
