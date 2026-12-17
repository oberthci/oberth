package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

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
			requireTaskWaitDisplay(t, result, "ABCDEFGHIJKLMNOPQRSTUVWXYZ")
		})
	}
}

func requireTaskWaitDisplay(t *testing.T, result apicontract.WaitResult, taskID string) string {
	t.Helper()
	raw, _ := json.Marshal(result)
	params, _ := json.Marshal(map[string]string{"taskId": taskID})
	display, ok := displayBridge(t.Context(), nil, client.ToolDisplay{Name: "run_wait", Params: params, Result: raw})
	if !ok || strings.Contains(display, "oberth run wait ") {
		t.Fatal("Task display still offers a CLI wait", display)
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
