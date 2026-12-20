package client

import (
	"context"
	"encoding/json"
	"os"

	"github.com/oberthci/oberth/internal/apicontract"
)

type channelPassiveReadKey struct{}

type attribution struct {
	session, label string
	group, source  string
	booking        *int64
}

// Attribution is display metadata. Standalone calls never acquire a bridge lease.
func attributedParams(ctx context.Context, raw json.RawMessage, by attribution) json.RawMessage {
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
	if by.session != "" {
		meta[apicontract.LeaseSessionMeta], _ = json.Marshal(by.session)
	}
	if ctx.Value(footerPollKey{}) == true {
		meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
	}
	if passive, channel := ctx.Value(channelPassiveReadKey{}).(bool); channel {
		if passive {
			meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
		} else {
			meta[apicontract.ChannelWatchMeta] = json.RawMessage(`true`)
		}
	}
	delete(meta, apicontract.AgentBookingMeta)
	if by.booking != nil {
		meta[apicontract.AgentBookingMeta], _ = json.Marshal(*by.booking)
	}
	delete(meta, apicontract.AgentLeaseGroupMeta)
	delete(meta, apicontract.AgentLeaseSourceMeta)
	if by.group != "" {
		meta[apicontract.AgentLeaseGroupMeta], _ = json.Marshal(by.group)
	}
	if by.source != "" {
		meta[apicontract.AgentLeaseSourceMeta], _ = json.Marshal(by.source)
	}
	host, _ := os.Hostname()
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(by.label)
	meta[apicontract.ClientHostMeta], _ = json.Marshal(shortIssueHost(host))
	params["_meta"], _ = json.Marshal(meta)
	raw, _ = json.Marshal(params)
	return raw
}
