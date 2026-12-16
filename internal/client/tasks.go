package client

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Hosts receive canonical rendering inside the final task result as on foreground calls.
func (b *bridge) displayTask(ctx context.Context, req rpcRequest, data []byte) []byte {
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
	formatted := b.display(ctx, req, name, nested)
	var final map[string]json.RawMessage
	if json.Unmarshal(formatted, &final) != nil {
		return data
	}
	result["result"] = final["result"]
	envelope["result"], _ = json.Marshal(result)
	encoded, _ := json.Marshal(envelope)
	return encoded
}
