package client

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
)

type rpcRequest = apicontract.MCPRequest
type rpcExchange struct {
	request  rpcRequest
	progress func() error
	bridge   bool
}

func (w rpcExchange) toolRequest(name string, input json.RawMessage) ([]byte, error) {
	params := map[string]json.RawMessage{}
	if len(w.request.Params) == 0 {
		w.request.Params, _ = apicontract.WithClientMetadata(nil)
	}
	if len(w.request.Params) > 0 {
		if err := json.Unmarshal(w.request.Params, &params); err != nil {
			return nil, err
		}
	}
	if params == nil {
		params = map[string]json.RawMessage{}
	}
	// Remove aliases before replacing fields so unsanitized arguments cannot
	// travel beside the canonical values or win case-insensitive decoding.
	for key := range params {
		if strings.EqualFold(key, "name") || strings.EqualFold(key, "arguments") {
			delete(params, key)
		}
	}
	if !w.bridge {
		meta := w.request.Metadata().Meta
		if meta == nil {
			meta = apicontract.ClientMetadata()
		}
		host, _ := os.Hostname()
		meta[apicontract.ClientHostMeta], _ = json.Marshal(shortIssueHost(host))
		params["_meta"], _ = json.Marshal(meta)
	}
	params["name"], _ = json.Marshal(name)
	params["arguments"] = input
	var err error
	w.request.Params, err = json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return json.Marshal(w.request)
}
