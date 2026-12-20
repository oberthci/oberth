package client

import (
	"context"
	"encoding/json"
	"os"

	"github.com/oberthci/oberth/internal/apicontract"
)

type channelPassiveReadKey struct{}

// Attribution is display metadata. Standalone calls never acquire a bridge lease.
func attributedParams(ctx context.Context, raw json.RawMessage, session string) json.RawMessage {
	var params map[string]json.RawMessage
	_ = json.Unmarshal(raw, &params)
	if params == nil {
		params = map[string]json.RawMessage{}
	}
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(params["_meta"], &meta)
	if meta == nil {
		meta = map[string]json.RawMessage{}
	}
	if session != "" {
		meta[apicontract.LeaseSessionMeta], _ = json.Marshal(session)
	}
	if passive, channel := ctx.Value(channelPassiveReadKey{}).(bool); channel {
		if passive {
			meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
		} else {
			meta[apicontract.ChannelWatchMeta] = json.RawMessage(`true`)
		}
	}
	host, _ := os.Hostname()
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(os.Getenv("OBERTH_AGENT"))
	meta[apicontract.ClientHostMeta], _ = json.Marshal(shortIssueHost(host))
	params["_meta"], _ = json.Marshal(meta)
	raw, _ = json.Marshal(params)
	return raw
}
