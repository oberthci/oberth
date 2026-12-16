package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestTransportAttributionSources(t *testing.T) {
	for _, source := range []string{"bridge", "agent", "hold", "lease", "none", "footer", "footer-bridge", "ping", "resources", "tasks"} {
		t.Run(source, func(t *testing.T) {
			c, raw, expected, ctx := attributionRequest(t, source, "")
			calls := 0
			c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				checkAttributionWire(t, r.Body, expected)
				return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
			})
			resp, err := c.send(ctx, http.MethodPost, raw, nil)
			if err != nil || calls != 1 {
				t.Fatal("attributed request not sent", calls, err)
			}
			_ = resp.Body.Close()
		})
	}
}

func TestTransportAttributionEncodedByteLimit(t *testing.T) {
	for _, source := range []string{"bridge", "agent", "hold", "lease", "none"} {
		t.Run(source, func(t *testing.T) {
			for _, extra := range []int{0, 1} {
				checkAttributionByteLimit(t, source, extra)
			}
		})
	}
}

func checkAttributionByteLimit(t *testing.T, source string, extra int) {
	t.Helper()
	_, _, empty, _ := attributionRequest(t, source, "")
	padding := strings.Repeat("x", apicontract.RequestBytes-len(empty)+extra)
	c, raw, expected, ctx := attributionRequest(t, source, padding)
	if len(raw) >= apicontract.RequestBytes || len(expected) != apicontract.RequestBytes+extra {
		t.Fatal("invalid augmented boundary fixture", len(raw), len(expected))
	}
	calls := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		checkAttributionWire(t, r.Body, expected)
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	resp, err := c.send(ctx, http.MethodPost, raw, nil)
	if extra == 0 {
		if err != nil || calls != 1 {
			t.Fatal("exact augmented budget refused", calls, err)
		}
		_ = resp.Body.Close()
	} else if err == nil || calls != 0 || !strings.Contains(err.Error(), "request") {
		t.Fatal("oversized augmented request sent", calls, err)
	}
}

func attributionRequest(t *testing.T, source, padding string) (*Client, []byte, []byte, context.Context) {
	t.Helper()
	t.Setenv("OBERTH_AGENT", "")
	c := testClient(t, roundTrip(nil), nil)
	ctx := t.Context()
	meta := map[string]any{"fixture": "retained", apicontract.ObserverMeta: true}
	params := map[string]any{"name": "issue_get", "arguments": map[string]any{"id": 7, "padding": padding}, "_meta": meta}
	wire := map[string]any{"jsonrpc": "2.0", "id": "request", "method": "tools/call", "params": params}
	switch source {
	case "bridge", "footer-bridge":
		c.leaseSession = "bridge-session"
	case "agent", "footer":
		t.Setenv("OBERTH_AGENT", "fixture-agent")
	case "hold":
		params["name"] = "run_get"
	case "ping", "resources", "tasks":
		wire["method"] = map[string]string{"ping": "ping", "resources": "resources/read", "tasks": "tasks/get"}[source]
	case "lease":
		meta[apicontract.LeaseSessionMeta] = "explicit-session"
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	if source == "footer" || source == "footer-bridge" {
		ctx = context.WithValue(ctx, footerPollKey{}, true)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	meta[apicontract.ClientAgentMeta] = os.Getenv("OBERTH_AGENT")
	meta[apicontract.ClientHostMeta] = shortIssueHost(host)
	if source == "bridge" {
		meta[apicontract.LeaseSessionMeta] = "bridge-session"
	}
	expected, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	return c, raw, expected, ctx
}

func checkAttributionWire(t *testing.T, body io.Reader, expected []byte) {
	t.Helper()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	var actual, want any
	if json.Unmarshal(got, &actual) != nil || json.Unmarshal(expected, &want) != nil || !reflect.DeepEqual(actual, want) {
		t.Fatal("attribution changed request fields or lost labels", len(got), len(expected))
	}
}
