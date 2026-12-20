package client

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
)

// ReadEvents reads owned or explicit events with one blocking call.
func (c *Client) ReadEvents(ctx context.Context, args apicontract.EventsWaitArgs) (apicontract.EventResult, error) {
	if c.channelIdentity != nil {
		ctx = context.WithValue(ctx, channelPassiveReadKey{}, args.Snapshot && args.AfterID != nil)
	}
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
