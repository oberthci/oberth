package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
)

func displayBridge(_ context.Context, _ *client.Client, view client.ToolDisplay) (string, bool) {
	display, ok := Display(view.Name, view.Result)
	if !ok || view.Name != "run_wait" {
		return display, ok
	}
	var input struct{ Arguments apicontract.RunWaitArgs }
	var result apicontract.WaitResult
	if json.Unmarshal(view.Result, &result) != nil {
		return display, ok
	}
	_ = json.Unmarshal(view.Params, &input)
	if !waitShowsHolds(input.Arguments.Until, result.HasHoldNotice()) || waitReplyDelivered(result) || !result.HasHoldNotice() {
		return display, ok
	}
	for _, h := range result.HeldNotices {
		if h.Blocked() {
			result.HoldRefusals = append(result.HoldRefusals, apicontract.HoldRefusal{HeldNotice: h, Reason: h.Reason})
		}
	}
	current, _ := json.Marshal(result)
	display, _ = Display(view.Name, current)
	var out bytes.Buffer
	a := application{out: agentDisplayWriter{&out}}
	_ = renderHoldEnds(a.out, result.HoldEnds)
	for _, h := range result.HeldNotices {
		if h.Actionable && !slices.Contains(input.Arguments.AfterHolds, h.ContinuationKey()) {
			_ = renderHeldPickup(a.out, h)
		}
	}
	_ = a.nextHoldContinuation(result, input.Arguments.AfterHolds)
	return display + safeDisplay(out.String()), true
}
