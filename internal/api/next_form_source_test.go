package api_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextFormRemedyComesFromProducer(t *testing.T) {
	for _, scope := range []string{"admin", "read", ":push"} {
		t.Run(scope, func(t *testing.T) {
			source := publicerr.New(publicerr.Conflict, "Issue view is too large.", "Read the selected issue alone.", nil).
				WithNext(stepmodel.NextCall("issue_get", map[string]any{"id": int64(9223372036854775807)}))
			source.Context = []string{"Keep this required context."}
			target := &fake.Handler[apicontract.IssueGetArgs, model.Issue]{}
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: source}
				b.IssueGet.Handler = target
			})
			nextFormListing(t, f, scope)
			w := nextFormRPC(f, "run_get", map[string]any{"id": "12345678", "view": "full"})

			body := nextFormRefusalText(t, w.Body.Bytes())
			inputs, _, calls := target.Observed()
			if len(inputs) != 0 || calls != 0 {
				t.Fatal("advice prepared or executed its target", inputs, calls)
			}
			var got struct {
				Remedy *struct {
					Name      string
					Arguments map[string]json.RawMessage
					Message   string
				}
				Context []string
			}
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatal(err)
			}
			if got.Remedy == nil || got.Remedy.Name != "issue_get" || string(got.Remedy.Arguments["id"]) != "9223372036854775807" || len(got.Remedy.Arguments) != 1 || got.Remedy.Message != source.Remedy() || !reflect.DeepEqual(got.Context, source.Context) {
				t.Fatal("request replaced the producer's remedy", body)
			}
		})
	}
}

func TestNextFormDoesNotInventRemedies(t *testing.T) {
	for _, code := range []publicerr.Code{publicerr.InvalidInput, publicerr.NotFound, publicerr.Forbidden, publicerr.Invariant} {
		t.Run(string(code), func(t *testing.T) {
			problem := publicerr.New(code, "The selected input needs attention.", "Correct the selected field before continuing.", nil)
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: problem}
			})
			w := nextFormRPC(f, "run_get", map[string]any{"id": "12345678"})
			var wire struct {
				Result struct{ Content []struct{ Text string } }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) != 1 {
				t.Fatal(w.Body.String(), err)
			}
			var got struct {
				Remedy string
				Reason string
			}
			if err := json.Unmarshal([]byte(wire.Result.Content[0].Text), &got); err != nil || got.Remedy == "" {
				t.Fatal("prose acquired an inferred call", w.Body.String(), err)
			}
			if code != publicerr.Invariant && (got.Remedy != problem.Remedy() || got.Reason != problem.Reason()) {
				t.Fatal(w.Body.String())
			}
		})
	}
}

func TestNextFormValidatesProducerArguments(t *testing.T) {
	for _, tc := range []struct {
		name, tool, args string
		valid            bool
	}{
		{"valid", "run_get", `{"id":"12345678"}`, true},
		{"no required id", "run_get", `{}`, false},
		{"wrong type", "run_get", `{"id":42}`, false},
		{"empty required string", "run_get", `{"id":""}`, false},
		{"null optional string", "run_get", `{"id":"12345678","view":null}`, false},
		{"schema field case", "run_get", `{"ID":"12345678"}`, false},
		{"unknown field", "run_get", `{"id":"12345678","invented":true}`, false},
		{"above limit", "run_get", `{"id":"12345678","step_limit":101}`, false},
		{"null arguments", "run_list", `null`, false},
		{"input byte limit", "run_get", `{"id":"` + strings.Repeat("a", apicontract.RequestBytes) + `"}`, false},
		{"array limit", "run_list", `{"repos":[` + strings.Repeat(`"origin/team/widget",`, 32) + `"origin/team/widget"]}`, false},
		{"array item type", "issue_get_many", `{"ids":["1"]}`, false},
		{"empty array", "issue_get_many", `{"ids":[]}`, false},
		{"fractional integer", "issue_get", `{"id":1.5}`, false},
		{"overflow integer", "issue_get", `{"id":9223372036854775808}`, false},
		{"empty object", "run_list", `{}`, true},
		{"nested required field", "run_check", `{"repo":"origin/team/widget","files":[{}]}`, false},
		{"unknown tool", "invented_tool", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var args map[string]any
			decoder := json.NewDecoder(strings.NewReader(tc.args))
			decoder.UseNumber()
			if err := decoder.Decode(&args); err != nil {
				t.Fatal(err)
			}
			problem := publicerr.New(publicerr.Conflict, "The selected view needs attention.", "Read the selected view before continuing.", nil).WithNext(stepmodel.NextCall(tc.tool, args))
			f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
				b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: problem}
			})
			w := nextFormRPC(f, "run_get", map[string]any{"id": "abcdef12"})
			var wire struct {
				Result struct{ Content []struct{ Text string } }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) != 1 {
				t.Fatal(w.Body.String(), err)
			}
			var got struct{ Remedy json.RawMessage }
			if err := json.Unmarshal([]byte(wire.Result.Content[0].Text), &got); err != nil {
				t.Fatal(err)
			}

			assertProducerRemedy(t, got.Remedy, tc.valid, stepmodel.NextStep{Name: tc.tool, Message: problem.Remedy()})
		})
	}
}

func TestNextFormHiddenRemedyStaysProse(t *testing.T) {
	problem := publicerr.New(publicerr.Forbidden, "An operator must perform this action.", "Ask the operator to inspect the publication.", nil).
		WithNext(stepmodel.NextCall("publication_list", map[string]any{"repo": "origin/team/widget"}))
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Error: problem}
	})
	names := nextFormListing(t, f, ":push")
	if names["publication_list"] {
		t.Fatal("fixture did not hide recovery tool")
	}
	w := nextFormRPC(f, "run_get", map[string]any{"id": "12345678"})
	var wire struct {
		Result struct{ Content []struct{ Text string } }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) != 1 {
		t.Fatal(w.Body.String(), err)
	}
	var got struct{ Remedy string }
	if err := json.Unmarshal([]byte(wire.Result.Content[0].Text), &got); err != nil || got.Remedy != problem.Remedy() {
		t.Fatal("hidden call was substituted or lost its prose", w.Body.String(), err)
	}
}

func TestNextFormTaskRemedyComesFromProducer(t *testing.T) {
	problem := publicerr.New(publicerr.Conflict, "The observation needs a fresh issue read.", "Read the selected issue alone.", nil).WithNext(stepmodel.NextCall("issue_get", map[string]any{"id": 73}))
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Error: problem}
	})
	created := taskRequest(f, "tools/call", map[string]any{"name": "events_wait", "arguments": map[string]any{"own": true}}, true)
	var task struct{ Result struct{ TaskID string } }
	if err := json.Unmarshal(created.Body.Bytes(), &task); err != nil || task.Result.TaskID == "" {
		t.Fatal(created.Body.String(), err)
	}
	completed := taskRequest(f, "tasks/get", map[string]any{"taskId": task.Result.TaskID}, true)

	var got struct {
		Error *struct {
			Data struct{ Remedy stepmodel.NextStep }
		}
	}
	if err := json.Unmarshal(completed.Body.Bytes(), &got); err != nil || got.Error == nil {
		t.Fatal(completed.Body.String(), err)
	}
	remedy := got.Error.Data.Remedy
	if remedy.Name != "issue_get" || remedy.Arguments["id"] != float64(73) || remedy.Message != problem.Remedy() {
		t.Fatal("Task changed the source's remedy", completed.Body.String())
	}

}

func TestNextFormValidatesOtherAdviceArguments(t *testing.T) {
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Next: stepmodel.NextCall("run_get", map[string]any{"id": 42})}}}
	})
	w := nextFormRPC(f, "run_get", map[string]any{"id": "12345678"})
	var wire struct {
		Result struct {
			StructuredContent struct{ Next stepmodel.NextStep }
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || wire.Result.StructuredContent.Next.Name != "run_list" || len(wire.Result.StructuredContent.Next.Arguments) != 0 {
		t.Fatal("ordinary advice skipped schema validation", w.Body.String(), err)
	}
}

func nextFormRefusalText(t *testing.T, data []byte) string {
	t.Helper()
	var wire struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(data, &wire); err != nil || !wire.Result.IsError || len(wire.Result.Content) != 1 {
		t.Fatal(string(data), err)
	}
	return wire.Result.Content[0].Text
}

func assertProducerRemedy(t *testing.T, data json.RawMessage, valid bool, want stepmodel.NextStep) {
	t.Helper()
	if valid {
		var call stepmodel.NextStep
		if err := json.Unmarshal(data, &call); err != nil || call.Name != want.Name {
			t.Fatal("valid producer call lost", string(data), err)
		}
		return
	}
	var prose string
	if err := json.Unmarshal(data, &prose); err != nil || prose != want.Message {
		t.Fatal("invalid producer call offered", string(data), err)
	}
}
