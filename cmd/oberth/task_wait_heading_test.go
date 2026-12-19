package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestTaskWaitHeadingUsesTaskContinuation(t *testing.T) {
	for _, scenario := range []string{"refused", "timed-out"} {
		t.Run(scenario, func(t *testing.T) {
			result := bridgeWaitResult(scenario)
			result.Run.Next = stepmodel.NextCall("run_wait", map[string]any{"id": result.Run.ID})
			if result.TimedOut {
				result.HeldNotices = nil
			}
			raw, _ := json.Marshal(result)
			foreground, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Result: raw})
			if !ok || !strings.Contains(foreground, "next: oberth run wait deadbeef\n") || strings.Contains(foreground, "after_task") {
				t.Fatal("foreground wait heading changed", foreground)
			}
			// The server names a held Task's continuation as the run's next step.
			taskID := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
			result.Run.Next = stepmodel.NextCall("run_wait", map[string]any{"id": result.Run.ID, "until": "held", "after_task": taskID})
			requireTaskWaitDisplay(t, result, taskID)
		})
	}
}

// Each Task keeps its own tool and until; only a held Task continues by after_task.
func TestTaskWaitHeadingKeepsToolAndUntil(t *testing.T) {
	seed, _ := nativeRefusalStatus(t)
	for _, until := range []string{"finished", "any", "commit_wait"} {
		t.Run(until, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := frozenRefusalStatus(t, seed)
				requests := 0
				call := refusalTaskClient(t, f, &requests)
				tool, args := "run_wait", any(apicontract.RunWaitArgs{ID: f.run.ID, Until: until, TimeoutS: 3})
				want := `next: run_wait {"id":"` + f.run.ID + `","until":"` + until + `"}` + "\n"
				if until == "commit_wait" {
					tool, args = until, apicontract.WaitArgs{ID: f.run.ID, TimeoutS: 3}
					want = `next: commit_wait {"id":"` + f.run.ID + `"}` + "\n"
				}
				first := call("tools/call", map[string]any{"name": tool, "arguments": args})
				payload := refusalTaskPayload(t, call("tasks/get", map[string]any{"taskId": first.TaskID}))
				raw, _ := json.Marshal(payload)
				params, _ := json.Marshal(map[string]string{"taskId": first.TaskID})
				display, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Params: params, Result: raw})
				if !ok || strings.Count(display, want) != 1 || strings.Contains(display, "after_task") || strings.Contains(display, "Next hold:") {
					t.Fatal("Task heading lost its tool or until", want, display)
				}
			})
		})
	}
}

func requireTaskWaitDisplay(t *testing.T, result apicontract.WaitResult, taskID string) string {
	t.Helper()
	raw, _ := json.Marshal(result)
	params, _ := json.Marshal(map[string]string{"taskId": taskID})
	display, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Params: params, Result: raw})
	if !ok || strings.Contains(display, "oberth run wait ") || strings.Contains(strings.ToLower(display), "cursor") {
		t.Fatal("Task display still offers a CLI wait", display)
	}
	if strings.Count(display, `"after_task"`) != 1 || strings.Contains(display, "Next hold:") {
		t.Fatal("Task wait call is not printed once", display)
	}
	_, recipe, found := strings.Cut(display, "next: run_wait ")
	if !found {
		t.Fatal("Task wait heading missing", display)
	}
	var args apicontract.RunWaitArgs
	want := apicontract.RunWaitArgs{ID: result.Run.ID, Until: "held", AfterTask: taskID}
	if err := json.Unmarshal([]byte(strings.Split(recipe, "\n")[0]), &args); err != nil || !reflect.DeepEqual(args, want) {
		t.Fatal("wrong Task wait heading", display, err)
	}
	return display
}

// A Task keeps no cursors: its timeout line names the Task's own next wait.
func TestTaskTimeoutNamesItsOwnContinuation(t *testing.T) {
	taskID := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, c := range []struct{ name, tool, until, want string }{
		{"held", "run_wait", "held", "timed_out:true: call run_wait again with after_task.\n"},
		{"finished", "run_wait", "finished", "timed_out:true: call run_wait again.\n"},
		{"default", "run_wait", "", "timed_out:true: call run_wait again.\n"},
		{"commit", "commit_wait", "", "timed_out:true: call commit_wait again.\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := bridgeWaitResult("timed-out")
			result.HeldNotices, result.HoldEndCursor, result.AfterHolds = nil, 7, []string{"key"}
			result.Run.Next = stepmodel.TaskWait(c.tool, result.Run.ID, c.until, taskID)
			raw, _ := json.Marshal(result)
			params, _ := json.Marshal(map[string]string{"taskId": taskID})
			display, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Params: params, Result: raw})
			if !ok || strings.Count(display, c.want) != 1 || strings.Contains(strings.ToLower(display), "cursor") || strings.Contains(display, "after_holds") {
				t.Fatal("Task timeout line does not name its own continuation", c.want, display)
			}
			if strings.Count(display, "next: "+result.Run.Next.CallText()+"\n") != 1 {
				t.Fatal("Task heading lost its call", display)
			}
			foreground, _ := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Result: raw})
			if !strings.Contains(foreground, apicontract.WaitTimeoutGuidance) {
				t.Fatal("foreground timeout guidance changed", foreground)
			}
		})
	}
}
