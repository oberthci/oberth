package publicerr

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRefusalOwnsProducerCall(t *testing.T) {
	next := stepmodel.NextCall("issue_get", map[string]any{"id": int64(73), "nested": map[string]any{"values": []any{"before"}}})
	problem := New(Conflict, "Read was refused.", "Read the issue by itself.", nil).WithNext(next)
	next.Arguments["id"] = int64(74)
	next.Arguments["nested"].(map[string]any)["values"].([]any)[0] = "after"
	for _, err := range []error{problem, fmt.Errorf("private wrapper: %w", problem), errors.Join(problem, problem)} {
		classified := Classify(err)
		raw, encodeErr := json.Marshal(classified)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		var got struct{ Remedy stepmodel.NextStep }
		if err := json.Unmarshal(raw, &got); err != nil || got.Remedy.Name != "issue_get" || got.Remedy.Arguments["id"] != float64(73) || got.Remedy.Message != problem.Remedy() || got.Remedy.Arguments["nested"].(map[string]any)["values"].([]any)[0] != "before" {
			t.Fatal(string(raw), err)
		}
		if classified.Reason() != problem.Reason() || classified.Remedy() != problem.Remedy() || !errors.Is(classified, problem) {
			t.Fatal("call changed public prose or cause", classified)
		}
	}
}

func TestCombinedRefusalDoesNotSelectARecovery(t *testing.T) {
	first := New(Conflict, "First read was refused.", "Read the selected issue alone.", nil).WithNext(stepmodel.NextCall("issue_get", map[string]any{"id": 73}))
	for _, other := range []*Error{
		New(Conflict, "Second read was refused.", "Read the selected issue alone.", nil).WithNext(stepmodel.NextCall("issue_get", map[string]any{"id": 74})),
		New(Conflict, "Second read was refused.", "Correct the selected issue.", nil),
		New(Conflict, "Second read was refused.", "Read the selected issue alone.", nil),
	} {
		raw, err := json.Marshal(Classify(errors.Join(first, other)))
		if err != nil {
			t.Fatal(err)
		}
		var got struct{ Remedy string }
		if err := json.Unmarshal(raw, &got); err != nil || got.Remedy == "" {
			t.Fatal("combined problems invented a recovery", string(raw), err)
		}
	}
}
