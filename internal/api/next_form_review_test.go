package api_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/publicerr"
	"testing"
)

func TestRVNextFormInvalidSelectorRemedy(t *testing.T) {
	f := setup(t, nil)
	w := nextFormRPC(f, "run_get", map[string]any{"id": 42})
	var wire struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) != 1 {
		t.Fatal(w.Body.String(), err)
	}
	var problem struct {
		Reason string
		Code   publicerr.Code
		Remedy json.RawMessage
		Detail string
	}
	if err := json.Unmarshal([]byte(wire.Result.Content[0].Text), &problem); err != nil {
		t.Fatal(err)
	}
	t.Logf("first refusal: %s", wire.Result.Content[0].Text)
	var prose string
	if err := json.Unmarshal(problem.Remedy, &prose); err != nil || prose != "Use the expected field type and range." || problem.Code != publicerr.InvalidInput || problem.Detail != `field "id": expected a string, got number` {
		t.Fatal("invalid input must keep correction instructions without repeating the rejected selector", string(problem.Remedy), err)
	}
}
