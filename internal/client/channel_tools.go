package client

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func channelToolDefinition() any {
	return map[string]any{
		"name": "channel_catch_up", "description": "Recover retained CI facts after the last received event_id. Pushes are hints; this event list is the record.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"event_id": map[string]any{"type": "integer", "minimum": 0}}, "required": []string{"event_id"}, "additionalProperties": false},
		"annotations": map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}
}

func (b *bridge) channelTool(ctx context.Context, req rpcRequest) {
	var params struct {
		Name      string
		Arguments map[string]json.RawMessage
	}
	if json.Unmarshal(req.Params, &params) != nil || params.Name != "channel_catch_up" {
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "Method not found."}})
		_ = b.emit(ctx, data)
		return
	}
	var after *int64
	if len(params.Arguments) != 1 || json.Unmarshal(params.Arguments["event_id"], &after) != nil || after == nil || *after < 0 {
		b.rpcError(req.ID, -32602, failure("bridge_input", nil))
		return
	}
	result, err := b.channelCatchUp(ctx, *after)
	if err != nil {
		b.rpcError(req.ID, -32000, err)
		if ctx.Err() == nil && !channelOutage(err) {
			b.stopChannel(err)
		}
		return
	}
	text, _ := json.Marshal(result)
	b.rpcResult(req, map[string]any{"content": []map[string]string{{"type": "text", "text": string(text)}}, "isError": false})
}

type channelHistory struct {
	Facts         []channelNotice `json:"facts"`
	NextEventID   int64           `json:"next_event_id"`
	HasMore       bool            `json:"has_more"`
	Gap           bool            `json:"gap"`
	LostAfterID   *int64          `json:"lost_after_id,omitempty"`
	LostThroughID int64           `json:"lost_through_id,omitempty"`
}

func (b *bridge) channelCatchUp(ctx context.Context, after int64) (channelHistory, error) {
	out := channelHistory{Facts: []channelNotice{}, NextEventID: after}
	size := 0
	for {
		args := apicontract.EventsWaitArgs{Own: true, Kinds: model.CIFactKinds(), AfterID: new(out.NextEventID), Snapshot: true, Limit: 200}
		page, err := b.client.ReadEvents(ctx, args)
		if err != nil {
			return out, err
		}
		if page.Gap {
			out.Gap, out.LostAfterID = true, new(after)
			out.LostThroughID = max(out.LostThroughID, page.PrunedThroughID)
		}
		if !out.appendFacts(page.Events, &size) {
			out.HasMore = true
			return out, nil
		}
		if !page.HasMore {
			out.NextEventID = page.NextAfterID
			return out, nil
		}
		if page.NextAfterID <= *args.AfterID {
			return out, failure("reply", nil)
		}
		out.NextEventID = page.NextAfterID
	}
}

func (out *channelHistory) appendFacts(events []model.AgentEvent, size *int) bool {
	for _, e := range events {
		fact := channelFact(e)
		encoded, _ := json.Marshal(fact)
		if *size+len(encoded) > apicontract.ResponseBytes/2 {
			return false
		}
		if fact.Content != "" {
			out.Facts = append(out.Facts, fact)
			*size += len(encoded)
		}
		out.NextEventID = e.ID
	}
	return true
}
