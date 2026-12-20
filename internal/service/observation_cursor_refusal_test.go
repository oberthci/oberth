package service_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestTaskWaitCLICursorsGiveTaskRecovery(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	who := workerCaller()
	who.CredentialID = "credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	for _, field := range []string{"after_holds", "hold_end_cursor", "both"} {
		untils := []string{"held", "finished", "any"}
		if field == "hold_end_cursor" {
			untils = untils[1:]
		}
		for _, after := range []string{"", strings.Repeat("A", 26)} {
			for _, until := range untils {
				t.Run(field+after+until, func(t *testing.T) {
					args := apicontract.RunWaitArgs{ID: runID, Until: until, AfterTask: after}
					if field != "hold_end_cursor" {
						args.AfterHolds = []string{"node:pod:1"}
					}
					if field != "after_holds" {
						args.HoldEndCursor = 7
					}
					checkTaskCursorRecovery(t, taskCursorRefusalText(t, server.Handler(), args), args)
				})
			}
		}
	}
}

func taskCursorRefusalText(t *testing.T, handler http.Handler, args apicontract.RunWaitArgs) string {
	t.Helper()
	wire := rvTaskWire("tools/call", map[string]any{"name": "run_wait", "arguments": args})
	body, _ := json.Marshal(wire)
	request := httptest.NewRequest("POST", "/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Authorization", "Bearer valid")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var reply struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || response.Code != 200 || !reply.Result.IsError || len(reply.Result.Content) != 1 {
		t.Fatal("Task cursor was not refused", response.Body.String(), err)
	}
	return reply.Result.Content[0].Text
}

type taskCursorRefusal struct {
	Code           publicerr.Code
	Reason, Remedy string
	Context        []string
}

func checkTaskCursorRecovery(t *testing.T, text string, args apicontract.RunWaitArgs) {
	t.Helper()
	var problem taskCursorRefusal
	if err := json.Unmarshal([]byte(text), &problem); err != nil {
		t.Fatal(err)
	}
	if problem.Code != publicerr.InvalidInput || publicerr.CheckMessage(problem.Reason, 80) != nil || publicerr.CheckMessage(problem.Remedy, 120) != nil {
		t.Fatal("invalid refusal", problem)
	}
	if len(args.AfterHolds) == 0 {
		if !strings.Contains(problem.Reason, "hold_end_cursor requires a held Task wait") || !strings.Contains(problem.Remedy, "omit hold_end_cursor") {
			t.Fatal("wrong recovery for a hold-end cursor", problem)
		}
		return
	}
	checkAfterHoldsRecovery(t, args, problem)
}

func checkAfterHoldsRecovery(t *testing.T, args apicontract.RunWaitArgs, problem taskCursorRefusal) {
	t.Helper()
	if !strings.Contains(problem.Reason, "after_task") || len(problem.Context) != 1 {
		t.Fatal("missing Task recovery", problem)
	}
	var next apicontract.RunWaitArgs
	if err := json.Unmarshal([]byte(strings.TrimPrefix(problem.Context[0], "Next: run_wait ")), &next); err != nil {
		t.Fatal("recovery is not a run_wait call", problem.Context, err)
	}
	after := args.AfterTask
	if after == "" {
		after = "<taskId>"
	}
	want := apicontract.RunWaitArgs{ID: args.ID, Until: "held", AfterTask: after}
	if !reflect.DeepEqual(next, want) || !strings.Contains(problem.Remedy, "server taskId") {
		t.Fatal("wrong Task recovery call", next, problem)
	}
}

func TestDefaultFinishedTaskRejectsHoldEndCursor(t *testing.T) {
	f, _, _, h := realNoticeFixture(t)
	who := adminCaller()
	who.CredentialID = "credential"
	server := serviceHTTPServer(t, f, apifake.NewAuth(who))
	args := apicontract.RunWaitArgs{ID: h.RunID, HoldEndCursor: 7}
	text := taskCursorRefusalText(t, server.Handler(), args)
	if !strings.Contains(text, "hold_end_cursor requires a held Task wait") {
		t.Fatal(text)
	}
}

func TestCommitTaskCursorRefusalUnchanged(t *testing.T) {
	f, _, _, _ := realNoticeFixture(t)
	raw, _ := json.Marshal(apicontract.WaitArgs{ID: runID, HoldEndCursor: 7})
	_, err := f.s.CreateTask(t.Context(), workerCaller(), "commit_wait", raw)
	requireCode(t, err, publicerr.InvalidInput)
	problem := publicerr.Classify(err)
	if problem.Reason() != "Invalid field: hold_end_cursor." || problem.Remedy() != "Correct the named field and retry." || len(problem.Context) != 0 {
		t.Fatal("commit_wait acquired run_wait recovery advice", problem)
	}
}
