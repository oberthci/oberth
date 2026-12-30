package client

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func channelTools() []any {
	return []any{channelCatchUpTool(), channelReplyTool()}
}

func channelReplyTool() any {
	return map[string]any{
		"name":        "channel_reply",
		"description": "Claim your notified hold with a short public work note. Opens the hold and returns its end. Never include secrets. If uncertain, inspect run_hold_list before acting again.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":              map[string]any{"type": "string", "description": "Full run ID from the notice."},
				"step":            map[string]any{"type": "string"},
				"pod_uid":         map[string]any{"type": "string"},
				"hold_generation": map[string]any{"type": "integer", "minimum": 1},
				"note":            map[string]any{"type": "string", "minLength": 1, "maxLength": 80},
			},
			"required":             []string{"id", "step", "pod_uid", "hold_generation", "note"},
			"additionalProperties": false,
		},
		"annotations": map[string]bool{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": false},
	}
}

func channelCatchUpTool() any {
	return map[string]any{
		"name": "channel_catch_up", "description": "Recover retained channel facts after the last received event_id. Pushes are hints; this event list is the record.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"event_id": map[string]any{"type": "integer", "minimum": 0}}, "required": []string{"event_id"}, "additionalProperties": false},
		"annotations": map[string]bool{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}
}

func (b *bridge) channelTool(ctx context.Context, req rpcRequest) {
	var params struct {
		Name      string
		Arguments map[string]json.RawMessage
	}
	if json.Unmarshal(req.Params, &params) != nil {
		b.rpcError(req.ID, -32602, failure("bridge_input", nil))
		return
	}
	switch params.Name {
	case "channel_reply":
		if b.client.channelInfo.Load() == nil || len(params.Arguments) != 5 {
			b.rpcError(req.ID, -32602, failure("bridge_input", nil))
			return
		}
		b.channelReply(ctx, req, params.Arguments)
	case "channel_catch_up":
		b.channelCatchUpRequest(ctx, req, params.Arguments)
	default:
		b.channelMethodMissing(req)
	}
}

func (b *bridge) channelCatchUpRequest(ctx context.Context, req rpcRequest, args map[string]json.RawMessage) {
	var after *int64
	if len(args) != 1 || json.Unmarshal(args["event_id"], &after) != nil || after == nil || *after < 0 {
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

// Use the normal claim transport, including its uncertain-mutation handling.
// Host metadata, tool names and optional claim controls never cross this boundary.
func (b *bridge) channelReply(ctx context.Context, req rpcRequest, args map[string]json.RawMessage) {
	var q apicontract.RunHoldClaimArgs
	if json.Unmarshal(args["id"], &q.ID) != nil || q.ID == "" ||
		json.Unmarshal(args["step"], &q.Step) != nil || q.Step == "" ||
		json.Unmarshal(args["pod_uid"], &q.PodUID) != nil || q.PodUID == nil || *q.PodUID == "" ||
		json.Unmarshal(args["hold_generation"], &q.HoldGeneration) != nil || q.HoldGeneration < 1 ||
		json.Unmarshal(args["note"], &q.Note) != nil || strings.TrimSpace(q.Note) == "" {
		b.rpcError(req.ID, -32602, failure("bridge_input", nil))
		return
	}
	d, _ := toolDefinition("run_hold_claim")
	req.Params = nil
	data, _ := json.Marshal(q)
	b.forwardTool(ctx, req, bridgeTool{definition: d, arguments: data})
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
		args := apicontract.EventsWaitArgs{Own: true, Kinds: model.ChannelKinds(), AfterID: new(out.NextEventID), Snapshot: true, Limit: 200}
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
