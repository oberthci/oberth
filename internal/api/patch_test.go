package api_test

import (
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssistPatchTransportSurface(t *testing.T) {
	f := setup(t, nil)
	handler := f.bindings.RunPatch.Handler.(*fake.Handler[apicontract.RunPatchArgs, apicontract.RunPatch])
	handler.Value = apicontract.RunPatch{BaseCommit: "base", SHA256: "digest", Patch: "private patch", Available: true, Complete: true}
	w := rpc(f, "run_patch", map[string]any{"id": "12345678", "sha256": "digest", "byte_offset": 1, "max_bytes": 10})
	if !strings.Contains(w.Body.String(), "private patch") {
		t.Fatal("MCP patch read missing", w.Body.String())
	}
	r := httptest.NewRequest("GET", "/api/runs/12345678/patch?sha256=digest&byte_offset=1&max_bytes=10", nil)
	r.Header.Set("Authorization", "Bearer valid")
	w = httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, modernRequest(r))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "private patch") {
		t.Fatal("GET patch route missing", w.Code, w.Body.String())
	}
	inputs, _, calls := handler.Observed()
	if calls != 2 || len(inputs) != 2 || inputs[1].ID != "12345678" || inputs[1].ByteOffset != 1 || inputs[1].SHA256 != "digest" || inputs[1].MaxBytes != 10 {
		t.Fatal("transports bypassed canonical binding", inputs, calls)
	}
}
