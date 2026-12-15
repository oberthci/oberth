package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Each foreground wait can end at the server cap before the CLI deadline.
func (a application) waitRun(ctx context.Context, session *flowSession, call remoteCall) (json.RawMessage, bool, error) {
	name, seconds := apicontract.TimeoutSeconds(call.definition, call.input)
	deadline := a.config.Time().Add(time.Duration(seconds) * time.Second)
	var args map[string]json.RawMessage
	if err := json.Unmarshal(call.input, &args); err != nil {
		return nil, false, err
	}
	held := string(args["until"]) == `"held"`
	data := json.RawMessage(`{"timed_out":true}`)
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		next, refused, expired, err := a.waitRunCall(ctx, session, call, deadline)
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
		if held {
			data, refused, err = a.filterWaitHolds(ctx, session, holdWait{deadline: deadline, previous: call.afterHolds}, &result)
			if err != nil || refused {
				return data, refused, err
			}
			args["until"], _ = json.Marshal(waitHoldUntil(result, session.waitHolds))
		}
		left := deadline.Sub(a.config.Time())
		if waitRunComplete(result, left) {
			return data, false, nil
		}

		// Round up because the wire timeout has whole-second precision.
		args[name], _ = json.Marshal(int((left + time.Second - 1) / time.Second))
		call.input, _ = json.Marshal(args)
	}
}

// Share one response allowance across renewals, retries and reads.
func (a application) waitRunCall(ctx context.Context, session *flowSession, call remoteCall, deadline time.Time) (json.RawMessage, bool, bool, error) {
	request, cancel := context.WithTimeout(ctx, deadline.Add(30*time.Second).Sub(a.config.Time()))
	defer cancel()
	next, refused, err := session.callRead(request, call)
	expired := err != nil && request.Err() == context.DeadlineExceeded && ctx.Err() == nil
	return next, refused, expired, err
}

func waitRunComplete(result apicontract.WaitResult, remaining time.Duration) bool {
	return !result.TimedOut || remaining <= 0
}
