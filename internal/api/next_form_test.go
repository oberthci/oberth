package api_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextFormRefusalUsesListedTool(t *testing.T) {
	for _, pushOnly := range []bool{false, true} {
		f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{PrepareError: publicerr.New(publicerr.NotFound, "Run not found.", "List runs with oberth run list and select a visible run.", nil).WithNext(stepmodel.NextCall("run_list", map[string]any{}))}
		})
		if pushOnly {
			c := admin()
			c.Actor.Admin = false
			c.Actor.Scope = []string{":push"}
			f.auth.Set(c, nil)
		}
		w := rpc(f, "run_get", map[string]any{"id": "12345678"})
		var reply struct {
			Result struct {
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || len(reply.Result.Content) != 1 {
			t.Fatal(w.Body.String(), err)
		}
		var problem map[string]any
		if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &problem); err != nil {
			t.Fatal(err)
		}
		remedy, ok := problem["remedy"].(map[string]any)
		if !ok || remedy["name"] != "run_list" || remedy["arguments"] == nil {
			t.Fatalf("remedy is not a listed tool call: %s", reply.Result.Content[0].Text)
		}
	}
}

func TestNextFormCallsBelongToCallerListing(t *testing.T) {
	for _, scope := range []string{"admin", "read", ":push"} {
		t.Run(scope, func(t *testing.T) {
			f := nextFormFixture(t)
			names := nextFormListing(t, f, scope)
			for _, tool := range []string{"run_get", "run_hold_list", "run_wait", "events_wait"} {
				args := map[string]any{"id": "12345678"}
				if tool == "events_wait" {
					args = map[string]any{"own": true}
				}
				assertNextReply(t, nextFormRPC(f, tool, args), names)
			}
		})
	}
}

func nextFormFixture(t *testing.T) *fixture {
	t.Helper()
	return setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		run := stepmodel.RunSummary{ID: "12345678", Next: stepmodel.NextCall("promote", map[string]any{"repo": "origin/team/widget", "sha": "12345678"})}
		hold := model.LiveHold{HeldNotice: model.HeldNotice{RunID: run.ID, Step: "build #1", FirstCommand: stepmodel.NextCall("run_logs", map[string]any{"id": run.ID, "step": "build #1"})}, Remedy: "List holds, then retry with the current pod UID and generation."}
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: run}}
		b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{hold}}}
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &run, HeldNotices: []model.HeldNotice{hold.HeldNotice}}}
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, NextCommand: stepmodel.NextCall("publication_list", map[string]any{"repo": "origin/team/widget"})}}}}}
	})
}

func nextFormListing(t *testing.T, f *fixture, scope string) map[string]bool {
	t.Helper()
	c := admin()
	if scope != "admin" {
		c.Actor.Admin = false
	}
	if scope == ":push" {
		c.Actor.Scope = []string{":push"}
	}
	f.auth.Set(c, nil)
	listing := request(f, "POST", "/mcp", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	var listed struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal(listing.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Result.Tools {
		names[tool.Name] = true
	}
	return names
}

func assertNextReply(t *testing.T, w *httptest.ResponseRecorder, names map[string]bool) {
	t.Helper()
	var wire struct {
		Result struct {
			Content           []struct{ Text string }
			StructuredContent any
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) == 0 {
		t.Fatal(w.Body.String(), err)
	}
	var value any
	if err := json.Unmarshal([]byte(wire.Result.Content[0].Text), &value); err != nil {
		t.Fatal(err)
	}
	if countNextCalls(t, value, names) == 0 {
		t.Fatal("reply lost guidance", w.Body.String())
	}
	if countNextCalls(t, wire.Result.StructuredContent, names) == 0 {
		t.Fatal("structured reply lost guidance", w.Body.String())
	}
}

func countNextCalls(t *testing.T, value any, listed map[string]bool) int {
	t.Helper()
	count := 0
	switch object := value.(type) {
	case []any:
		for _, child := range object {
			count += countNextCalls(t, child, listed)
		}
	case map[string]any:
		for key, child := range object {
			count += countNextField(t, key, child, listed)
		}
	}
	return count
}

func countNextField(t *testing.T, key string, child any, listed map[string]bool) int {
	t.Helper()
	switch key {
	case "data":
		return 0
	case "next", "first_command", "next_command", "remedy":
		if key == "remedy" {
			if _, prose := child.(string); prose {
				return 0
			}
		}
		call, ok := child.(map[string]any)
		if !ok {
			t.Fatalf("%s is not a tool call: %#v", key, child)
		}
		name, _ := call["name"].(string)
		if !listed[name] || call["arguments"] == nil {
			t.Fatalf("%s offers an unlisted call: %#v", key, call)
		}
		return 1
	default:
		return countNextCalls(t, child, listed)
	}
}

func nextFormRPC(f *fixture, name string, args any) *httptest.ResponseRecorder {
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{}`)
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": args, "_meta": meta})
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}
	body, _ := json.Marshal(wire)
	request := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(response, request)
	return response
}

func TestNextFormWithoutToolsOffersNoCall(t *testing.T) {
	f := setup(t, nil)
	nextFormListing(t, f, "read")
	c := admin()
	c.Actor.Scope = []string{"metrics"}
	f.auth.Set(c, nil)
	w := nextFormRPC(f, "run_get", map[string]any{"id": "12345678"})
	var wire struct {
		Result struct{ Content []struct{ Text string } }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.Content) != 1 {
		t.Fatal(w.Body.String(), err)
	}
	var problem map[string]any
	if err := json.Unmarshal([]byte(wire.Result.Content[0].Text), &problem); err != nil {
		t.Fatal(err)
	}
	if _, prose := problem["remedy"].(string); !prose {
		t.Fatal("a caller without tools needs prose, not an unavailable action", problem)
	}
}

func TestNextFormTaskResultsUseCallerListing(t *testing.T) {
	for _, scope := range []string{"admin", "read", ":push"} {
		t.Run(scope, func(t *testing.T) {
			f := nextFormFixture(t)
			names := nextFormListing(t, f, scope)
			created := taskRequest(f, "tools/call", map[string]any{"name": "events_wait", "arguments": map[string]any{"own": true}}, true)
			var task struct{ Result struct{ TaskID string } }
			if err := json.Unmarshal(created.Body.Bytes(), &task); err != nil || task.Result.TaskID == "" {
				t.Fatal(created.Body.String(), err)
			}
			completed := taskRequest(f, "tasks/get", map[string]any{"taskId": task.Result.TaskID}, true)
			var wire struct {
				Result struct{ Result json.RawMessage }
			}
			if err := json.Unmarshal(completed.Body.Bytes(), &wire); err != nil || len(wire.Result.Result) == 0 {
				t.Fatal(completed.Body.String(), err)
			}
			envelope, _ := json.Marshal(map[string]any{"result": wire.Result.Result})
			response := httptest.NewRecorder()
			_, _ = response.Write(envelope)
			assertNextReply(t, response, names)
		})
	}
}

func TestNextFormLeavesEventDataOpaque(t *testing.T) {
	data := json.RawMessage(`{"z":1,"remedy":"invented data","next":"invented data"}`)
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.EventsWait.Handler = &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{Value: apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, Data: data, NextCommand: stepmodel.NextCall("run_get", map[string]any{"id": "12345678"})}}}}}
	})
	w := nextFormRPC(f, "events_wait", map[string]any{"own": true})
	var wire struct {
		Result struct{ StructuredContent apicontract.EventResult }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil || len(wire.Result.StructuredContent.Events) != 1 {
		t.Fatal(w.Body.String(), err)
	}
	if !bytes.Equal(wire.Result.StructuredContent.Events[0].Data, data) {
		t.Fatal("opaque event data became guidance", string(wire.Result.StructuredContent.Events[0].Data))
	}
}

func TestNextFormSkillTrimsRepeatedRecipes(t *testing.T) {
	for _, file := range []struct {
		path   string
		before int
	}{
		{"skills/oberth-ci/SKILL.md", 4235},
		{"skills/oberth-ci/references/fix-resume.md", 3228},
	} {
		data, err := os.ReadFile(file.path)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) >= file.before {
			t.Errorf("%s: %d bytes; must shrink from %d", file.path, len(data), file.before)
		}
		for _, removed := range []string{"If run_wait blocks:", "At terminal read `run_get", "Blocking MCP: `run_wait"} {
			if bytes.Contains(data, []byte(removed)) {
				t.Errorf("next-line recipe remains in %s: %s", file.path, removed)
			}
		}
	}
}

func TestNextFormKeepsUnchangedJSON(t *testing.T) {
	record := apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "12345678", Status: stepmodel.RunPassed}}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: record}
	})
	w := nextFormRPC(f, "run_get", map[string]any{"id": record.ID})
	var wire struct {
		Result struct{ StructuredContent json.RawMessage }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(record)
	if !bytes.Equal(wire.Result.StructuredContent, want) {
		t.Fatal("unchanged facts were re-encoded", string(wire.Result.StructuredContent))
	}
}

func TestNextFormKeepsLargeIssueArguments(t *testing.T) {
	const id = int64(9223372036854775807)
	issue := model.Issue{ID: id, Next: stepmodel.NextCall("issue_get", map[string]any{"id": id})}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.IssueGet.Handler = &fake.Handler[apicontract.IssueGetArgs, model.Issue]{Value: issue}
	})
	w := nextFormRPC(f, "issue_get", map[string]any{"id": id})
	var wire struct {
		Result struct {
			StructuredContent struct {
				Next struct{ Arguments map[string]json.RawMessage }
			}
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire.Result.StructuredContent.Next.Arguments["id"]) != "9223372036854775807" {
		t.Fatal("advice rounded the issue ID", w.Body.String())
	}
}

func TestNextFormRemedyRoundTripKeepsJSON(t *testing.T) {
	result := apicontract.ExecResult{ExitCode: 1, Stdout: "inspection output", Stderr: "inspection diagnostic", Remedy: "Repair the generated output."}
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunHoldExec.Handler = &fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult]{Value: result}
	})
	w := nextFormRPC(f, "run_hold_exec", map[string]any{"id": "12345678", "step": "build", "argv": []string{"pwd"}})
	got, refused, _, err := apicontract.ToolPayloadForID(w.Body.Bytes(), json.RawMessage("1"))
	if err != nil || refused {
		t.Fatal(w.Body.String(), err)
	}
	want, _ := json.Marshal(result)
	if !bytes.Equal(got, want) {
		t.Fatal("typed caller JSON changed", string(got), string(want))
	}
}
