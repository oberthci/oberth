package fake

import (
	"net/http"
	"os"

	"github.com/oberthci/oberth/internal/apicontract"
)

// BridgeLeaseHandler lets transport fixtures exercise MCP over an API built
// without the lease store. Lease admission tests configure the real store.
func BridgeLeaseHandler(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get(apicontract.AgentLeaseHeader) {
		case BridgeLeaseToken:
			r.Header.Set(apicontract.AgentLeaseHeader, apicontract.AgentLeaseRegister)
		case apicontract.AgentLeaseRegister:
			if r.Header.Get("Mcp-Method") == "server/discover" {
				BridgeLeaseHeaders(w.Header())
			}
		}
		h.ServeHTTP(w, r)
	})
}

const BridgeLeaseToken = "fixture-agent-access"

func BridgeLeaseHeaders(h http.Header) {
	label := os.Getenv("OBERTH_AGENT")
	if label == "" {
		label = "operator"
	}
	h.Set(apicontract.AgentLeaseHeader, BridgeLeaseToken)
	h.Set(apicontract.AgentLeaseIDHeader, "fixture-lease")
	h.Set(apicontract.AgentLeaseLabelHeader, label)
}
