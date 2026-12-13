package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
)

// Each foreground wait can end at the server cap before the CLI deadline.
func (a application) waitRun(ctx context.Context, remote *client.Client, call remoteCall) (json.RawMessage, bool, error) {
	name, seconds := apicontract.TimeoutSeconds(call.definition, call.input)
	deadline := a.config.Time().Add(time.Duration(seconds) * time.Second)
	var args map[string]json.RawMessage
	if err := json.Unmarshal(call.input, &args); err != nil {
		return nil, false, err
	}
	data := json.RawMessage(`{"timed_out":true}`)
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		// Share one response allowance across renewals, retries and reads.
		request, cancel := context.WithTimeout(ctx, deadline.Add(30*time.Second).Sub(a.config.Time()))
		next, refused, err := callRemote(request, remote, call)
		expired := err != nil && request.Err() == context.DeadlineExceeded && ctx.Err() == nil
		cancel()
		if expired {
			return data, false, nil
		}
		if err != nil || refused {
			return next, refused, err
		}
		data = next
		var result apicontract.WaitResult
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, false, err
		}
		if string(args["until"]) == `"held"` {
			data, refused, err = a.filterWaitHolds(ctx, remote, holdWait{deadline: deadline, previous: call.afterHolds}, &result)
			if err != nil || refused {
				return data, refused, err
			}
		}
		left := deadline.Sub(a.config.Time())
		if !result.TimedOut || left <= 0 {
			return data, false, nil
		}
		// Round up because the wire timeout has whole-second precision.
		args[name], _ = json.Marshal(int((left + time.Second - 1) / time.Second))
		call.input, _ = json.Marshal(args)
	}
}
