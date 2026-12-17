package api_test

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestMCPAdviceFormatRefusesBeforeDispatch(t *testing.T) {
	f := setup(t, nil)
	for _, format := range []string{"", `"text"`, `null`, `1`} {
		request := wireRequest("tools/call", map[string]any{"name": "run_get", "arguments": map[string]any{"id": "12345678"}})
		body, _ := io.ReadAll(request.Body)
		var wire apicontract.MCPRequest
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Fatal(err)
		}
		var params map[string]json.RawMessage
		_ = json.Unmarshal(wire.Params, &params)
		var meta map[string]json.RawMessage
		_ = json.Unmarshal(params["_meta"], &meta)
		delete(meta, "io.oberth/adviceFormat")
		if format != "" {
			meta["io.oberth/adviceFormat"] = json.RawMessage(format)
		}
		params["_meta"], _ = json.Marshal(meta)
		wire.Params, _ = json.Marshal(params)
		body, _ = json.Marshal(wire)
		request.Body = io.NopCloser(strings.NewReader(string(body)))
		response := httptest.NewRecorder()
		f.server.Handler().ServeHTTP(response, request)
		var problem struct {
			Code           publicerr.Code
			Reason, Remedy string
		}
		if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil || response.Code != 400 || problem.Code != publicerr.InvalidInput || problem.Reason != "Oberth v0.30.66 client is required." || !strings.Contains(problem.Remedy, "client matching the server release") {
			t.Fatal("advice format must refuse before response decoding", format, response.Body.String(), err)
		}
	}
	h := f.bindings.RunGet.Handler.(*fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord])
	if inputs, _, calls := h.Observed(); len(inputs) != 0 || calls != 0 {
		t.Fatal("obsolete client reached handler", inputs, calls)
	}
}
