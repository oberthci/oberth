package main

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
)

// A retained Task may be read after its hold has ended; check before offering pickup.
func displayBridge(ctx context.Context, remote *client.Client, view client.ToolDisplay) (string, bool) {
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
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	row, _, _ := findCommand(commands(), []string{"run", "hold", "list"})
	args, _ := json.Marshal(apicontract.RunHoldListArgs{ID: result.Run.ID})
	data, refused, err := remote.Call(ctx, row.definition, args)
	var out bytes.Buffer
	a := application{out: agentDisplayWriter{&out}, diagnostic: agentDisplayWriter{&out}}
	if err != nil {
		return display + safeDisplay(errorRefusal(err).Reason) + "\n", true
	}
	if refused {
		if a.render(data, true, commonOptions{}) != nil {
			return display, ok
		}
		return display + safeDisplay(out.String()), true
	}
	var page apicontract.HoldPage
	if json.Unmarshal(data, &page) != nil {
		return display, ok
	}
	result.HoldRefusals = waitHoldRefusals(result.Run.ID, page.Holds, input.Arguments.AfterHolds)
	current, _ := json.Marshal(result)
	display, _ = Display(view.Name, current)
	if a.nextHoldCommand(view.Result, true, page.Holds, input.Arguments.AfterHolds) != nil {
		return display, ok
	}
	return display + safeDisplay(out.String()), true
}
