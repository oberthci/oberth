package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func displayBridge(_ context.Context, _ *client.Client, view client.ToolDisplay) (string, bool) {
	display, ok := Display(view.Name, view.Result)
	if !ok || view.Name != "run_wait" {
		return display, ok
	}
	var input struct {
		Arguments apicontract.RunWaitArgs
		TaskID    string `json:"taskId"`
	}
	var result apicontract.WaitResult
	if json.Unmarshal(view.Result, &result) != nil {
		return display, ok
	}
	_ = json.Unmarshal(view.Params, &input)
	for _, h := range result.HeldNotices {
		if waitShowsHolds(input.Arguments.Until, result.HasHoldNotice()) && h.Blocked() && !slices.Contains(input.Arguments.AfterHolds, h.ContinuationKey()) && !slices.ContainsFunc(result.HoldRefusals, func(r apicontract.HoldRefusal) bool { return r.ContinuationKey() == h.ContinuationKey() }) {
			result.HoldRefusals = append(result.HoldRefusals, apicontract.HoldRefusal{HeldNotice: h, Reason: h.Reason})
		}
	}
	current, _ := json.Marshal(result)
	display, _ = Display(view.Name, current)
	display = taskWaitHeading(display, result, input.TaskID)
	if input.TaskID != "" && result.TimedOut {
		display = strings.Replace(display, apicontract.WaitTimeoutGuidance, taskTimeoutGuidance(result.Run), 1)
	}
	var out bytes.Buffer
	a := application{out: agentDisplayWriter{&out}}
	_ = a.nextHoldCommand(current, waitShowsHolds(input.Arguments.Until, result.HasHoldNotice()), input.Arguments.AfterHolds, input.TaskID)
	return display + safeDisplay(out.String()), true
}

// The server names a Task's own next wait; a Task heading shows it as the tool call.
func taskWaitHeading(display string, result apicontract.WaitResult, taskID string) string {
	if taskID == "" || result.Run == nil || result.Run.Next == nil || result.Run.Next.Name != "run_wait" && result.Run.Next.Name != "commit_wait" {
		return display
	}
	var before, after bytes.Buffer
	_ = renderNext(agentDisplayWriter{&before}, nextStepText(result.Run.Next))
	_ = renderNext(agentDisplayWriter{&after}, eventNextText(result.Run.Next))
	return strings.Replace(display, before.String(), after.String(), 1)
}

// A Task keeps no cursors: its timeout line names the Task's own next wait.
func taskTimeoutGuidance(run *stepmodel.RunSummary) string {
	if run == nil || run.Next == nil || run.Next.Name != "run_wait" && run.Next.Name != "commit_wait" {
		return "timed_out:true: call again."
	}
	if _, held := run.Next.Arguments["after_task"]; held {
		return "timed_out:true: call " + run.Next.Name + " again with after_task."
	}
	return "timed_out:true: call " + run.Next.Name + " again."
}
