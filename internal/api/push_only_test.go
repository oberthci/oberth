package api_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPushOnlyCredentialsKeepSamePolicy(t *testing.T) {
	for _, credential := range []string{"bearer", "certificate", "both"} {
		for _, origin := range []string{"", "https://direct.example", "https://web.example"} {
			t.Run(credential+"/"+origin, func(t *testing.T) { checkPushOnlyCredentials(t, credential, origin) })
		}
	}
}

func checkPushOnlyCredentials(t *testing.T, credential, origin string) {
	t.Helper()
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) {
		c.BrowserOrigins = []string{"https://direct.example"}
		c.BearerBrowserOrigins = []string{"https://web.example"}
	})
	who := admin()
	who.Actor.Admin, who.Actor.Scope = false, []string{":push", "origin/team/widget"}
	f.auth.Set(who, nil)
	for _, tool := range []string{"run_get", "run_cancel"} {
		w := pushOnlyCredentialRequest(f, credential, origin, tool)
		if credential != "bearer" && origin == "https://web.example" {
			if w.Code != 403 {
				t.Fatal("extra origin authorized certificate", w.Code)
			}
			continue
		}
		if tool == "run_get" {
			assertSuccess(t, w)
		} else {
			assertPushOnlyRefusal(t, w)
		}
	}
	h := f.bindings.RunCancel.Handler.(*fake.Handler[apicontract.RunCancelArgs, apicontract.Receipt])
	if _, _, calls := h.Observed(); calls != 0 {
		t.Fatal("push-only action reached handler", calls)
	}
}

func pushOnlyCredentialRequest(f *fixture, credential, origin, tool string) *httptest.ResponseRecorder {
	r := wireRequest("tools/call", map[string]any{"name": tool, "arguments": map[string]any{"id": "11111111"}})
	r.Header.Del("Authorization")
	if credential != "certificate" {
		r.Header.Set("Authorization", "Bearer valid")
	}
	if credential != "bearer" {
		r.TLS = reviewCertificate(f)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	return w
}

func assertPushOnlyRefusal(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	payload, refused, _, err := apicontract.ToolPayloadForID(w.Body.Bytes(), json.RawMessage(`"wire"`))
	var problem struct {
		Code string `json:"code"`
	}
	if err != nil || !refused || json.Unmarshal(payload, &problem) != nil || problem.Code != "forbidden" {
		t.Fatal("push-only control accepted", w.Code, w.Body.String(), err)
	}
}
