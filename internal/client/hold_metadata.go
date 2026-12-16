package client

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/apicontract"
	"os"
	"strings"
)

func holdAttribution(name string) bool {
	return strings.HasPrefix(name, "run_") || name == "events_wait" || name == "commit_wait"
}

// Attribution is display metadata. Standalone calls never acquire a bridge lease.
func attributedParams(raw json.RawMessage, session string) json.RawMessage {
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
	host, _ := os.Hostname()
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(os.Getenv("OBERTH_AGENT"))
	meta[apicontract.ClientHostMeta], _ = json.Marshal(shortIssueHost(host))
	params["_meta"], _ = json.Marshal(meta)
	raw, _ = json.Marshal(params)
	return raw
}
