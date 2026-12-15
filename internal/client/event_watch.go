package client

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
)

// ObserveEvents retains the server task across reconnects; it never creates CI work.
func (c *Client) ObserveEvents(ctx context.Context, args apicontract.EventsWaitArgs) (apicontract.EventResult, error) {
	d, _ := toolDefinition("events_wait")
	input, err := json.Marshal(args)
	if err != nil {
		return apicontract.EventResult{}, err
	}
	req := eventTaskRequest("tools/call", nil)
	data, refused, err := c.call(ctx, d, input, rpcExchange{request: req, bridge: true})
	if err != nil {
		return apicontract.EventResult{}, err
	}
	if refused {
		return apicontract.EventResult{}, resultError(data)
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
		data, err := c.direct(ctx, eventTaskRequest("tasks/get", map[string]any{"taskId": task.TaskID}))
		if err != nil {
			return apicontract.Task{}, err
		}
		task, err = decodeEventTask(data)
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

func eventTaskRequest(method string, params map[string]any) rpcRequest {
	if params == nil {
		params = map[string]any{}
	}
	meta := apicontract.ClientMetadata()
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
