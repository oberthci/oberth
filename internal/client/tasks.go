package client

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/restartretry"
)

func observationTool(name string) bool {
	return name == "run_wait" || name == "wait" || name == "events_wait" || name == "promote_status"
}

func (c *Client) observeTask(ctx context.Context, d apicontract.Definition, input, data json.RawMessage) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout(d, input))
	defer cancel()
	var wire struct {
		Result apicontract.Task `json:"result"`
	}
	if json.Unmarshal(data, &wire) != nil || wire.Result.TaskID == "" {
		return nil, failure("reply", nil)
	}
	id := wire.Result.TaskID
	first := true
	for {
		result, done, err := observedTaskResult(wire.Result, id)
		if done || err != nil {
			return result, err
		}
		interval := taskPollInterval(wire.Result.PollIntervalMS)
		if !first {
			if err := c.wait(ctx, interval); err != nil {
				return nil, failure("cancelled", err)
			}
		}
		first = false
		data, err := c.taskRequest(ctx, "tasks/get", id)
		if err != nil {
			return nil, err
		}
		if json.Unmarshal(data, &wire) != nil {
			return nil, failure("reply", nil)
		}
	}
}

func (c *Client) taskRequest(ctx context.Context, method, id string) (json.RawMessage, error) {
	deadline, _ := ctx.Deadline()
	budget := restartretry.New(c.now(), deadline)
	for {
		data, retry, err := c.taskAttempt(ctx, method, id)
		if !retry {
			return data, err
		}
		delay, ok := budget.Next(c.now())
		if !ok {
			return nil, err
		}
		if err := c.wait(ctx, delay); err != nil {
			return nil, failure("cancelled", err)
		}
	}
}

func (c *Client) taskAttempt(ctx context.Context, method, id string) (json.RawMessage, bool, error) {
	meta := apicontract.ClientMetadata()
	meta[apicontract.ClientCapabilitiesMeta] = json.RawMessage(`{"extensions":{"io.modelcontextprotocol/tasks":{}}}`)
	params, _ := json.Marshal(map[string]any{"taskId": id, "_meta": meta})
	body, _ := json.Marshal(apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: method, Params: params})
	request, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := c.send(request, http.MethodPost, body, nil)
	if err != nil {
		return nil, restartretry.Transient(err), requestFailure(apicontract.Definition{}, err)
	}
	defer resp.Body.Close()
	data, err := apicontract.ReadReply(resp, apicontract.RPCReplyBytes(apicontract.ResponseBytes))
	if err != nil {
		return nil, restartretry.Transient(err), failure("reply", err)
	}
	if resp.StatusCode != http.StatusOK {
		if retry, err := taskRPCFailure(data); err != nil {
			return nil, retry || restartretry.RetryableStatus(resp.StatusCode), err
		}
		return nil, restartretry.RetryableStatus(resp.StatusCode), resultError(data)
	}
	if kind, err := apicontract.ResultTypeForID(data, json.RawMessage("1")); err != nil || kind != "complete" {
		return nil, false, failure("reply", err)
	}
	if retry, err := taskRPCFailure(data); err != nil {
		return nil, retry, err
	}
	return data, false, nil
}

func taskRPCFailure(data json.RawMessage) (bool, error) {
	var wire struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &wire) != nil {
		return false, failure("reply", nil)
	}
	if wire.Error == nil {
		return false, nil
	}
	payload, refused, _, err := apicontract.ToolPayloadForID(data, json.RawMessage("1"))
	if err != nil || !refused {
		return false, failure("reply", err)
	}
	return wire.Error.Code == -32001, resultError(payload)
}

// Hosts receive canonical rendering inside the final task result as on foreground calls.
func (b *bridge) displayTask(req rpcRequest, data []byte) []byte {
	var envelope, result map[string]json.RawMessage
	if json.Unmarshal(data, &envelope) != nil || json.Unmarshal(envelope["result"], &result) != nil || len(result["result"]) == 0 {
		return data
	}
	nested, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result["result"]})
	payload, refused, _, err := apicontract.ToolPayloadForID(nested, req.ID)
	if err != nil || refused {
		return data
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(payload, &fields) != nil {
		return data
	}
	name := "events_wait"
	if fields["run"] != nil {
		name = "run_wait"
	} else if fields["promotion"] != nil {
		name = "promote_status"
	}
	formatted := b.display(req, name, nested)
	var final map[string]json.RawMessage
	if json.Unmarshal(formatted, &final) != nil {
		return data
	}
	result["result"] = final["result"]
	envelope["result"], _ = json.Marshal(result)
	encoded, _ := json.Marshal(envelope)
	return encoded
}

func (c *Client) resolveObservation(ctx context.Context, d apicontract.Definition, input, data json.RawMessage) (json.RawMessage, error) {
	kind, err := apicontract.ResultTypeForID(data, json.RawMessage("1"))
	if err != nil {
		return nil, failure("interaction", err)
	}
	if kind == "task" && observationTool(d.Name) {
		return c.observeTask(ctx, d, input, data)
	}
	if kind != "complete" {
		return nil, failure("interaction", nil)
	}
	return data, nil
}

func taskPollInterval(milliseconds int64) time.Duration {
	if milliseconds < 2000 {
		return 2 * time.Second
	}
	if milliseconds > 10000 {
		return 10 * time.Second
	}
	return time.Duration(milliseconds) * time.Millisecond
}

func observedTaskResult(task apicontract.Task, id string) (json.RawMessage, bool, error) {
	if task.TaskID != id {
		return nil, false, failure("reply", nil)
	}
	switch task.Status {
	case "completed":
		if !json.Valid(task.Result) {
			return nil, false, failure("reply", nil)
		}
		result, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "result": task.Result})
		return result, true, err
	case "failed", "cancelled":
		return nil, false, failure("observation", nil)
	case "working":
		return nil, false, nil
	default:
		return nil, false, failure("reply", nil)
	}
}
