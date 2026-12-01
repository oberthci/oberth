package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func webOriginComposition(t *testing.T, origins []string) *composition {
	t.Helper()
	c := testComposition(t)
	c.api.BeginDrain()
	data := configCase(t, func(config map[string]any) {
		if origins != nil {
			config["public"].(map[string]any)["web_urls"] = origins
		}
	})
	var err error
	c.config, err = decodeConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	c.enroll = &fake.Handler[model.InviteRedemption, model.InviteCertificate]{}
	if err = newTransport(t.Context(), c, io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.api.BeginDrain)
	return c
}

func webOriginRequest(c *composition, path string, origins []string, token string) *httptest.ResponseRecorder {
	params, _ := apicontract.WithClientMetadata(nil)
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "ping", Params: params}
	body, _ := json.Marshal(wire)
	if path == "/api/events/wait" {
		body = []byte(`{"snapshot":true}`)
	}
	r := httptest.NewRequest("POST", path, bytes.NewReader(body))
	r.Header = wire.Headers()
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if origins != nil {
		r.Header["Origin"] = origins
	}
	w := httptest.NewRecorder()
	c.api.Handler().ServeHTTP(w, r)
	return w
}

func TestConfiguredWebOriginsAllowBearerSessions(t *testing.T) {
	c := webOriginComposition(t, []string{"https://web.example:9443", "https://xn--bcher-kva.example", "https://UPPER.example:443", "https://[::1]:9443"})
	for _, path := range []string{"/mcp", "/api/events/wait"} {
		for _, origin := range []string{"https://oberth.local", "https://web.example:9443", "https://xn--bcher-kva.example", "https://upper.example", "https://[::1]:9443"} {
			w := webOriginRequest(c, path, []string{origin}, "valid")
			if w.Code != 200 {
				t.Fatal("configured origin refused", path, origin, w.Code, w.Body.String())
			}
		}
		for _, token := range []string{"", "invalid"} {
			if w := webOriginRequest(c, path, []string{"https://web.example:9443"}, token); w.Code != 401 {
				t.Fatal("origin bypassed authentication", path, token, w.Code)
			}
		}
	}
}

func TestConfiguredWebOriginsKeepEnrollmentPrimary(t *testing.T) {
	c := webOriginComposition(t, []string{"https://web.example"})
	for _, tc := range []struct {
		origins []string
		status  int
	}{
		{nil, 200},
		{[]string{"https://oberth.local"}, 200},
		{[]string{"https://web.example"}, 403},
	} {
		if w := webOriginRequest(c, "/mcp/enroll", tc.origins, ""); w.Code != tc.status {
			t.Fatal("extra origins changed enrollment policy", tc.origins, w.Code, w.Body.String())
		}
	}
}

func TestWebOriginsRefuseUnconfiguredAndLookalikeOrigins(t *testing.T) {
	for _, configured := range [][]string{nil, {}, {"https://web.example:9443"}} {
		c := webOriginComposition(t, configured)
		for _, path := range []string{"/mcp", "/api/events/wait", "/mcp/enroll"} {
			for _, origins := range [][]string{
				{"https://unconfigured.example"}, {"https://web.example.evil:9443"},
				{"https://web.example:9444"}, {"https://web.example"}, {"http://web.example:9443"},
				{"https://web.example:9443/path"}, {"null"}, {""},
				{"https://web.example:9443", "https://web.example:9443"},
				{"https://web.example:9443 https://unconfigured.example"},
			} {
				w := webOriginRequest(c, path, origins, "valid")
				if w.Code != 403 || !strings.Contains(w.Body.String(), "MCP browser origin is not allowed.") {
					t.Fatal("unconfigured origin accepted", configured, path, origins, w.Code, w.Body.String())
				}
			}
		}
		if len(configured) == 0 {
			if w := webOriginRequest(c, "/mcp", []string{"https://web.example:9443"}, "valid"); w.Code != 403 {
				t.Fatal("default origin policy widened", w.Code)
			}
		}
	}
}

func TestWebOriginsKeepMissingOriginRules(t *testing.T) {
	for _, origins := range [][]string{nil, {}, {"https://web.example"}} {
		c := webOriginComposition(t, origins)
		for _, path := range []string{"/mcp", "/api/events/wait"} {
			for _, auth := range []struct {
				token  string
				status int
			}{{"valid", 200}, {"", 401}, {"invalid", 401}} {
				if w := webOriginRequest(c, path, nil, auth.token); w.Code != auth.status {
					t.Fatal("missing Origin changed authentication", origins, path, auth.token, w.Code, w.Body.String())
				}
			}
		}
	}
}

func TestWebURLFlagsReplaceOrClearSavedChoices(t *testing.T) {
	for _, name := range []string{"install", "upgrade"} {
		for _, tc := range []struct {
			args []string
			want []string
		}{
			{nil, nil},
			{[]string{"--web-url", "https://web.example", "--web-url=https://other.example:9443"}, []string{"https://web.example", "https://other.example:9443"}},
			{[]string{"--web-url="}, []string{}},
		} {
			r, err := installationChoicesFor(t, name, tc.args...)
			if err != nil || !reflect.DeepEqual(r.choices().WebURLs, tc.want) {
				t.Fatal("browser flags lost explicit choices", name, tc.args, err)
			}
		}
	}
}

func TestConfigWebURLsRequireHTTPSOriginsAndASCII(t *testing.T) {
	for _, address := range []string{"http://web.example", "https://*.example", "https://user@web.example", "https://web.example/", "https://web.example/path", "https://web.example?", "https://web.example#", "https://web.example:0", "https://web.example:65536", "https://web.example:"} {
		_, err := decodeConfig(configCase(t, func(c map[string]any) { c["public"].(map[string]any)["web_urls"] = []string{address} }))
		if err == nil || !strings.Contains(publicerr.Classify(err).Detail, "public.web_urls[0]") {
			t.Fatal("invalid browser origin accepted", address, err)
		}
	}
	_, err := decodeConfig(configCase(t, func(c map[string]any) { c["public"].(map[string]any)["web_urls"] = []string{"https://bücher.example"} }))
	if err == nil || !reflect.DeepEqual(publicerr.Classify(err).Context, []string{"public.web_urls[0]: https://xn--bcher-kva.example"}) {
		t.Fatal("browser host lacks punycode recovery", err)
	}
}

func TestWebURLMessageBounds(t *testing.T) {
	for _, key := range []string{"public-host", "web-url", "config"} {
		problem := serverError(key, nil)
		for _, bound := range []int{40, 80} {
			if err := publicerr.CheckMessage(problem.Reason(), bound); err != nil {
				t.Fatal(key, bound, err)
			}
		}
		if err := publicerr.CheckMessage(problem.Remedy(), 120); err != nil {
			t.Fatal(key, err)
		}
	}
}
