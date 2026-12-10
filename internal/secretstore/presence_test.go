package secretstore

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
)

type presenceCase struct {
	name, body       string
	status           int
	present, refused bool
}

func TestPresenceUsesOnlyListAndReturnsOnlyAnExactKey(t *testing.T) {
	for _, test := range []presenceCase{
		{"present", `{"data":{"keys":["key","key/","sibling"]}}`, 200, true, false},
		{"directory", `{"data":{"keys":["key/","sibling"]}}`, 200, false, false},
		{"absent", `{"errors":[]}`, 404, false, false},
		{"empty success", `{"data":{"keys":[]}}`, 200, false, false},
		{"empty whitespace", " { \"errors\" : [ ] }\n", 404, false, false},
		{"empty body", ``, 404, false, true},
		{"null body", `null`, 404, false, true},
		{"arbitrary body", `{"private":"store-response"}`, 404, false, true},
		{"malformed body", `{"errors":`, 404, false, true},
		{"null errors", `{"errors":null}`, 404, false, true},
		{"missing errors", `{}`, 404, false, true},
		{"unexpected data", `{"errors":[],"data":{"keys":[]}}`, 404, false, true},
		{"error and empty", `{"errors":["private-store-response"],"errors":[]}`, 404, false, true},
		{"error and data", `{"errors":["private-store-response"],"data":{"keys":["key"]}}`, 200, false, true},
		{"null keys", `{"data":{"keys":null}}`, 200, false, true},
		{"null key after match", `{"data":{"keys":["key",null]}}`, 200, false, true},
		{"empty key", `{"data":{"keys":[""]}}`, 200, false, true},
		{"non-string key", `{"data":{"keys":[123]}}`, 200, false, true},
		{"sealed", `{"private":"store-response"}`, 503, false, true},
		{"forbidden", `{"private":"store-response"}`, 403, false, true},
		{"invalid", `{"data":{"value":"private-store-value"}}`, 200, false, true},
	} {
		t.Run(test.name, func(t *testing.T) { checkPresenceCase(t, test) })
	}
}

func TestRVL17PresenceRejectsStoreRoutingFailure(t *testing.T) {
	checkPresenceCase(t, presenceCase{name: "missing mount", body: `{"errors":["no handler for route oberth/steps/step-one/registry/. route entry not found."]}`, status: 404, refused: true})
}

func TestRVL17PresenceRejectsNullKey(t *testing.T) {
	checkPresenceCase(t, presenceCase{name: "null key", body: `{"data":{"keys":[null]}}`, status: 200, refused: true})
}

func checkPresenceCase(t *testing.T, test presenceCase) {
	t.Helper()
	revoked := false
	client, err := New(Connection{URL: "https://store.oberth.svc", Transport: presenceTransport(t, test, &revoked)})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	writer := Writer{Client: client, Config: presenceConfig(), Token: func(context.Context) ([]byte, error) { return []byte("projection"), nil }}
	present, err := writer.Present(t.Context(), "step-one", "registry/key")
	if present != test.present || (err != nil) != test.refused || !revoked {
		t.Fatal("presence or session cleanup differs", present, err, revoked)
	}
	checkPresenceError(t, test, err)
}

func checkPresenceError(t *testing.T, test presenceCase, err error) {
	t.Helper()
	if err != nil && (test.status == 200 || test.status == 404) && publicerr.Classify(err).Code() != publicerr.Unavailable {
		t.Fatal("invalid listing did not return a generic unavailable error", err)
	}
	if err != nil && (strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "no handler") || publicerr.CheckMessage(publicerr.Classify(err).Reason(), 80) != nil) {
		t.Fatal("presence refusal exposed private data or exceeded bounds")
	}
}

func presenceTransport(t *testing.T, test presenceCase, revoked *bool) roundTrip {
	t.Helper()
	return func(r *http.Request) (*http.Response, error) {
		status, body := 200, `{"auth":{"client_token":"session"}}`
		switch r.URL.Path {
		case "/v1/auth/kubernetes/login":
		case "/v1/auth/token/revoke-self":
			*revoked = true
			status, body = 204, ""
		default:
			if r.Method != "LIST" || r.URL.Path != "/v1/oberth/steps/step-one/registry/" || r.Header.Get("X-Vault-Token") != "session" {
				t.Fatal("presence attempted a value read or another account", r.Method, r.URL.Path)
			}
			status, body = test.status, test.body
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func presenceConfig() Config {
	return Config{Mount: "oberth", AuthMount: "kubernetes", WriterRole: "oberth-writer", StepRole: "oberth-step", ServerNamespace: "oberth", PipelineNamespace: "oberth-runs", ServerAccount: "oberth", Audience: "oberth-store"}
}

func TestMissingBrokerValueRendersPathAndRemedy(t *testing.T) {
	c, err := New(Connection{URL: "https://delivery.invalid", Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Header: http.Header{BrokerOutcomeHeader: []string{"missing"}}, Body: io.NopCloser(strings.NewReader(`{"private":"store-response"}`))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	values, err := c.fetchBroker(t.Context(), []byte("pod-projection"), []string{"registry/key"})
	if err == nil || values != nil {
		t.Fatal("missing value was delivered")
	}
	text := err.Error()
	for _, want := range []string{"No value is stored for this path.", "Path: registry/key", "An administrator stores one", "Administrator: oberth secret put", "'registry/key' < <value-file>"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing-value refusal omitted %q: %s", want, text)
		}
	}
	if strings.Contains(text, "private") {
		t.Fatal("private store response entered missing-value output")
	}
}
