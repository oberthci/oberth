package client

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestRV1RunNextPreservesInitialRefusal(t *testing.T) {
	b := fake.Bindings()
	target := apicontract.RunDecision{RunID: strings.Repeat("a", 32), FixSHA: strings.Repeat("b", 40), ResumedFrom: strings.Repeat("c", 32), Revision: 1}
	b.RunNext.Handler = &fake.Handler[apicontract.RunNextArgs, apicontract.RunDecision]{Value: target}
	remote := testClient(t, handlerTransport(server(t, b)), nil)
	defer remote.Close()
	input, _ := json.Marshal(apicontract.RunNextArgs{ID: target.RunID})
	// Unanswered forms consume the actual server quota, without executing a run.
	wire := rpcExchange{request: rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: json.RawMessage(`{}`)}}
	params, _ := json.Marshal(map[string]any{"_meta": formMetadata()})
	wire.request.Params = params
	for range 64 {
		data, refused, _, err := remote.call(t.Context(), definition(t, "run_next"), input, wire)
		if err != nil || refused {
			t.Fatal(string(data), refused, err)
		}
		if _, _, err := decodeDecisionPrompt(data); err != nil {
			t.Fatal(err)
		}
	}
	payload, refused, err := remote.CallDecision(t.Context(), definition(t, "run_next"), input, func(context.Context, apicontract.RunDecision) (string, error) {
		t.Error("initial refusal prompted for an answer")
		return "accept", nil
	})
	if err != nil || !refused {
		t.Fatal("initial refusal was replaced", string(payload), refused, err)
	}
	var problem struct {
		Code           publicerr.Code
		Reason, Remedy string
	}
	if json.Unmarshal(payload, &problem) != nil || problem.Reason != "Run decision quota reached." || problem.Remedy != "Wait fifteen minutes for a decision to expire, then request it again." {
		t.Fatal("server reason or remedy was lost", string(payload))
	}
	h := b.RunRerun.Handler.(*fake.Handler[apicontract.RunRerunArgs, apicontract.Receipt])
	if args, _, calls := h.Observed(); len(args) != 0 || calls != 0 {
		t.Fatal("refusal dispatched a mutation")
	}
}
