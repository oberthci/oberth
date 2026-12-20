package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

const runWaitResponseAllowance = 30 * time.Second

// Each foreground wait can end at the server cap before the CLI deadline.
func (a application) waitRun(ctx context.Context, session *flowSession, call remoteCall) (json.RawMessage, bool, error) {
	name, seconds := apicontract.TimeoutSeconds(call.definition, call.input)
	deadline := a.config.Time().Add(time.Duration(seconds) * time.Second)
	session.leaseDeadline = deadline.Add(runWaitResponseAllowance)
	args, err := waitRunArgs(&call)
	if err != nil {
		return nil, false, err
	}
	var until string
	_ = json.Unmarshal(args["until"], &until)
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
		if waitShowsHolds(until, result.HasHoldNotice()) {
			data, refused, err = a.filterWaitHolds(ctx, session, holdWait{deadline: deadline, previous: call.afterHolds, until: until}, &result)
			if err != nil || refused {
				return data, refused, err
			}
			args["after_holds"], _ = json.Marshal(call.afterHolds)
		}
		args["hold_end_cursor"], _ = json.Marshal(result.HoldEndCursor)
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
	request, cancel := context.WithTimeout(ctx, deadline.Add(runWaitResponseAllowance).Sub(a.config.Time()))
	defer cancel()
	next, refused, err := session.callRead(request, call)
	expired := err != nil && request.Err() == context.DeadlineExceeded && ctx.Err() == nil
	return next, refused, expired, err
}

func waitRunComplete(result apicontract.WaitResult, remaining time.Duration) bool {
	return result.HasHoldNotice() || !result.TimedOut || remaining <= 0
}

// Keep wire and command-line continuations on the same identity list.
func waitRunArgs(call *remoteCall) (map[string]json.RawMessage, error) {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(call.input, &args); err != nil {
		return nil, err
	}
	if args["after_holds"] != nil {
		if call.afterHolds == nil {
			if err := json.Unmarshal(args["after_holds"], &call.afterHolds); err != nil {
				return nil, err
			}
		} else {
			args["after_holds"], _ = json.Marshal(call.afterHolds)
			call.input, _ = json.Marshal(args)
		}
	}
	return args, nil
}
