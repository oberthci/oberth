package client

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/restartretry"
)

// CIFactKinds is the standing watch's event selection for both CLI and channel.
func CIFactKinds() []string {
	return slices.Insert(model.StandingWatchKinds(), 1, string(model.EventRunHoldEnded))
}

// FollowEvents owns one cursor and one outstanding observation. The consumer
// must reject a gap before accepting events; returning an error stops the watch.
func (c *Client) FollowEvents(ctx context.Context, args apicontract.EventsWaitArgs, consume func(apicontract.EventResult) error) error {
	return followEventPages(ctx, args, c.ObserveEvents, consume)
}

// WatchEvents keeps one blocking read open without creating retained MCP Tasks.
func (c *Client) WatchEvents(ctx context.Context, args apicontract.EventsWaitArgs, consume func(apicontract.EventResult) error) error {
	return followEventPages(ctx, args, c.ReadEvents, consume)
}

func followEventPages(ctx context.Context, args apicontract.EventsWaitArgs, read func(context.Context, apicontract.EventsWaitArgs) (apicontract.EventResult, error), consume func(apicontract.EventResult) error) error {
	for {
		page, err := read(ctx, args)
		if err != nil {
			return err
		}
		if err := consume(page); err != nil {
			return err
		}
		args.AfterID = new(page.NextAfterID)
		args.Snapshot = false
	}
}

// ReadEvents uses the same event endpoint without requesting Task retention.
func (c *Client) ReadEvents(ctx context.Context, args apicontract.EventsWaitArgs) (apicontract.EventResult, error) {
	d, _ := toolDefinition("events_wait")
	input, err := json.Marshal(args)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	data, refused, err := c.Call(ctx, d, input)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	if refused {
		return apicontract.EventResult{}, resultError(data)
	}
	var out apicontract.EventResult
	if json.Unmarshal(data, &out) != nil || out.Gap && out.PrunedThroughID <= 0 {
		return out, failure("reply", nil)
	}
	return out, nil
}

// ObserveEvents retains the server task across reconnects; it never creates CI work.
func (c *Client) ObserveEvents(ctx context.Context, args apicontract.EventsWaitArgs) (apicontract.EventResult, error) {
	d, _ := toolDefinition("events_wait")
	input, err := json.Marshal(args)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	req := c.eventTaskRequest("tools/call", nil)
	c.eventSessionUsed.Store(true)
	data, refused, err := c.call(ctx, d, input, rpcExchange{request: req, bridge: true})
	if err != nil {
		return apicontract.EventResult{}, err
	}
	if refused {
		if problem, ok := resultRefusal(data); ok {
			return apicontract.EventResult{}, problem
		}
	}
	task, err := decodeEventTask(data)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	task, err = c.waitEventTask(ctx, task)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	return eventTaskResult(task)
}

func (c *Client) waitEventTask(ctx context.Context, task apicontract.Task) (apicontract.Task, error) {
	progress := c.now()
	for task.Status == "working" {
		if err := c.wait(ctx, max(apicontract.TaskPollInterval, time.Duration(task.PollIntervalMS)*time.Millisecond)); err != nil {
			return apicontract.Task{}, err
		}
		var err error
		task, err = c.readEventTask(ctx, task.TaskID)
		if err != nil {
			return apicontract.Task{}, err
		}
		if c.now().Sub(progress) >= 2*time.Minute && task.Status == "working" {
			if _, err := fmt.Fprintln(c.diagnostic, "Observing CI"); err != nil {
				return apicontract.Task{}, err
			}
			progress = c.now()
		}
	}
	if task.Status != "completed" {
		return apicontract.Task{}, failure("reply", nil)
	}
	return task, nil
}

func (c *Client) readEventTask(ctx context.Context, id string) (apicontract.Task, error) {
	identity, err := c.taskIdentity()
	if err != nil {
		return apicontract.Task{}, err
	}
	req := c.eventTaskRequest("tasks/get", map[string]any{"taskId": id})
	task, restarting, err := c.eventTaskAttempt(ctx, req)
	if !restarting {
		return task, err
	}
	// An explicit drain reply leaves the same durable task available after restart.
	ctx, cancel := context.WithTimeout(ctx, reconnectWindow)
	defer cancel()
	budget := restartretry.New(c.now(), c.now().Add(reconnectWindow))
	for restarting {
		delay, ok := budget.Next(c.now())
		if !ok {
			return task, err
		}
		if err := c.wait(ctx, delay); err != nil {
			return apicontract.Task{}, err
		}
		current, identityErr := c.taskIdentity()
		if identityErr != nil {
			return apicontract.Task{}, identityErr
		}
		if current != identity {
			return apicontract.Task{}, failure("profile", nil)
		}
		task, restarting, err = c.eventTaskAttempt(ctx, req)
	}
	return task, err
}

func (c *Client) eventTaskAttempt(ctx context.Context, req rpcRequest) (apicontract.Task, bool, error) {
	data, status, err := c.directResponse(ctx, req)
	if err != nil {
		return apicontract.Task{}, false, err
	}
	reply, err := directReply(status, data, req.ID)
	restarting := restartretry.RetryableStatus(status) && mismatchCode(data, req.ID) == 0
	if err != nil {
		return apicontract.Task{}, restarting, err
	}
	_, _, drain, _ := apicontract.ToolPayload(reply)
	task, err := decodeEventTask(reply)
	return task, restarting || drain, err
}

func eventTaskResult(task apicontract.Task) (apicontract.EventResult, error) {
	envelope, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": task.Result})
	payload, refused, _, err := apicontract.ToolPayload(envelope)
	if err != nil {
		return apicontract.EventResult{}, failure("reply", err)
	}
	if refused {
		return apicontract.EventResult{}, resultError(payload)
	}
	var out apicontract.EventResult
	if err := json.Unmarshal(payload, &out); err != nil {
		return out, failure("reply", err)
	}
	return out, nil
}

func (c *Client) eventTaskRequest(method string, params map[string]any) rpcRequest {
	if params == nil {
		params = map[string]any{}
	}
	meta := apicontract.ClientMetadata()
	meta[apicontract.LeaseSessionMeta], _ = json.Marshal(c.eventSession)
	meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
	params["_meta"] = meta
	raw, _ := json.Marshal(params)
	return rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: raw}
}

func decodeEventTask(data []byte) (apicontract.Task, error) {
	var reply struct {
		Result apicontract.Task
		Error  json.RawMessage
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return reply.Result, failure("reply", err)
	}
	if len(reply.Error) > 0 {
		var problem struct{ Data json.RawMessage }
		if json.Unmarshal(reply.Error, &problem) == nil {
			if err, ok := resultRefusal(problem.Data); ok {
				return reply.Result, err
			}
		}
		return reply.Result, failure("reply", nil)
	}
	if reply.Result.TaskID == "" {
		payload, refused, _, err := apicontract.ToolPayload(data)
		if err == nil && refused {
			return reply.Result, resultError(payload)
		}
		return reply.Result, failure("reply", nil)
	}
	return reply.Result, nil
}
