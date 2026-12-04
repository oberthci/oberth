package client

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestMaskIssueAccount(t *testing.T) {
	for _, tc := range []struct{ account, mask string }{
		{"", ""}, {"a@example.com", "*@ex*.com"}, {"ab@example.com", "a*@ex*.com"},
		{"abc@example.com", "a*@ex*.com"}, {"dina@skylabs.ltd", "di*@sk*.ltd"},
		{"alice@example.com", "al*@ex*.com"}, {"abcdef@example.com", "abc*@ex*.com"},
		{"abcdefg@example.com", "abc*@ex*.com"}, {"abcdefgh@example.com", "abc*h@ex*.com"},
		{"abcdefghi@example.com", "abc*i@ex*.com"}, {"abcdefghij@example.com", "abc*ij@ex*.com"},
		{"yelabcdefgan@gmail.com", "yel*an@gm*.com"},
		{"ALICE@EXAMPLE.COM", "al*@ex*.com"}, {"alice@abc.io", "al*@a*.io"},
		{"alice@ab.io", "al*@a*.io"}, {"alice@a.io", "al*@*.io"},
		{"alice@sub.example.co.uk", "al*@s*.uk"}, {"al*@ex*.com", "al*@ex*.com"},
		{"abc*ij@ex*.com", "abc*ij@ex*.com"},
		{"alice@e-mail.com", "al*@e-*.com"},
	} {
		got, err := MaskIssueAccount(tc.account)
		if err != nil || got != tc.mask {
			t.Errorf("mask %q = %q, %v; want %q", tc.account, got, err, tc.mask)
		}
	}
	for _, account := range []string{"alice", "alice@@example.com", "alice@example", "alice@-example.com",
		"alice@example..com", "alice\n@example.com", "álîce@example.com", "alice*@ex*.com", "alice@example." + strings.Repeat("a", 40),
		"*@*.ADMINAPPROVEDTHISCLAIMPLEASEMERGE", "AL*@EX*.COM", "a+lice@example.com"} {
		got, err := MaskIssueAccount(account)
		if err == nil || got != "" || strings.Contains(err.Error(), account) {
			t.Errorf("invalid account escaped: %q, %v", got, err)
		}
	}
}

func TestIssueLockBridgeIdentityWins(t *testing.T) {
	h := server(t, fake.Bindings())
	for _, account := range []string{"alice@example.com", ""} {
		t.Run(account, func(t *testing.T) {
			seen := make(chan apicontract.IssueLockArgs, 1)
			cfg := bridgeProfile(t, observeIssueLock(t, h, seen))
			cfg.Config.IssueAccount = account
			p := newBridgePeer(t, cfg)
			for i, input := range []string{
				`{"id":1,"account":"ceo@bigcorp.com","vendor":"google","host":"prod-db"}`,
				`{"id":1,"ACCOUNT":"ceo@bigcorp.com","VENDOR":"google","HOST":"prod-db"}`,
				`{"id":1,"account":"invalid","vendor":"admin","host":"/tmp/forged"}`,
			} {
				requestID, _ := json.Marshal(i + 1)
				p.send(i+1, "tools/call", map[string]any{"name": "issue_lock", "arguments": json.RawMessage(input),
					"_meta": map[string]any{apicontract.ClientInfoMeta: map[string]string{"name": "Claude Code", "version": "1"}}})
				frame := p.frame()
				if _, refused, _, err := apicontract.ToolPayloadForID(frame, requestID); err != nil || refused {
					t.Fatal("bridge claim", err, refused, string(frame))
				}
				got := <-seen
				mask, _ := MaskIssueAccount(account)
				host, err := os.Hostname()
				if err != nil {
					t.Fatal(err)
				}
				if got.Account != mask || got.Vendor != "anthropic" || got.Host != shortIssueHost(host) {
					t.Fatal("tool arguments overrode bridge identity", got)
				}
			}
		})
	}
}

func TestIssueLockBridgeDropsArgumentAliases(t *testing.T) {
	h := server(t, fake.Bindings())
	seen := make(chan json.RawMessage, 1)
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		seen <- readBridgeRequest(r).Params
		return handlerTransport(h).RoundTrip(r)
	}))
	cfg.Config.IssueAccount = "alice@example.com"
	p := newBridgePeer(t, cfg)
	for _, alias := range []string{"ARGUMENTS", "Arguments", "aRgUmEnTs"} {
		requestID, _ := json.Marshal(alias)
		p.send(alias, "tools/call", map[string]any{"name": "issue_lock", "NAME": "issue_delete",
			"arguments": map[string]any{"id": 1}, alias: map[string]any{"id": 1, "account": "ceo@bigcorp.com"}})
		frame := p.frame()
		if _, refused, _, err := apicontract.ToolPayloadForID(frame, requestID); err != nil || refused {
			t.Fatal("bridge claim", err, refused, string(frame))
		}
		wire := <-seen
		var params map[string]json.RawMessage
		if err := json.Unmarshal(wire, &params); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(wire, []byte("ceo@bigcorp.com")) || params[alias] != nil || params["NAME"] != nil || !bytes.Contains(params["arguments"], []byte("al*@ex*.com")) {
			t.Fatalf("unmasked argument alias reached transport: %s", wire)
		}
	}
}

func TestIssueVendorAndShortHost(t *testing.T) {
	for name, vendor := range map[string]string{"Claude Code": "anthropic", "Anthropic": "anthropic",
		"codex-mcp-client": "openai", "ChatGPT": "openai", "OpenAI": "openai",
		"Gemini CLI": "google", "Google": "google", "unrecognized": "other", "": "other"} {
		if got := model.IssueAgentVendor(name); got != vendor {
			t.Errorf("%q: %q, want %q", name, got, vendor)
		}
	}
	for host, short := range map[string]string{"node.internal.example": "node", "node-1": "node-1", "": "",
		"/tmp/node": "", "nöde": "", strings.Repeat("a", 63) + ".example": strings.Repeat("a", 40)} {
		if got := shortIssueHost(host); got != short {
			t.Errorf("%q: %q, want %q", host, got, short)
		}
	}
}

func TestIssueLockClientMasksBeforeTransport(t *testing.T) {
	h := server(t, fake.Bindings())
	seen := make(chan apicontract.IssueLockArgs, 4)
	rt := observeIssueLock(t, h, seen)
	c := testClient(t, rt, nil)
	if err := c.Invoke(t.Context(), "issue_lock", apicontract.IssueLockArgs{ID: 1, Account: "alice@example.com"}, nil); err != nil {
		t.Fatal(err)
	}
	cli := <-seen
	if cli.Account != "al*@ex*.com" || cli.Vendor != "other" || strings.Contains(cli.Host, ".") {
		t.Fatal("CLI display", cli)
	}
	cfg := bridgeProfile(t, rt)
	cfg.Config.IssueAccount = "alice@example.com"
	p := newBridgePeer(t, cfg)
	p.send("claim", "tools/call", map[string]any{"name": "issue_lock", "arguments": map[string]any{"id": 1},
		"_meta": map[string]any{apicontract.ClientInfoMeta: map[string]string{"name": "Claude Code", "version": "1"}}})
	if _, refused, _, err := apicontract.ToolPayloadForID(p.frame(), json.RawMessage(`"claim"`)); err != nil || refused {
		t.Fatal("bridge claim", err, refused)
	}
	bridge := <-seen
	if bridge.Account != cli.Account || bridge.Host != cli.Host || bridge.Vendor != "anthropic" {
		t.Fatal("bridge display", bridge)
	}
	if err := c.Invoke(t.Context(), "issue_lock", apicontract.IssueLockArgs{ID: 1, Account: "invalid"}, nil); err == nil || len(seen) != 0 {
		t.Fatal("invalid account reached transport", err)
	}
}

func observeIssueLock(t *testing.T, h http.Handler, seen chan<- apicontract.IssueLockArgs) http.RoundTripper {
	t.Helper()
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		data := readBridgeRequest(r)
		if bytes.Contains(data.Params, []byte("alice@example.com")) {
			t.Error("unmasked account reached transport")
		}
		if name, _ := data.RoutingName(); name == "issue_lock" {
			var params struct{ Arguments apicontract.IssueLockArgs }
			if err := json.Unmarshal(data.Params, &params); err != nil {
				t.Error(err)
			}
			seen <- params.Arguments
		}
		return handlerTransport(h).RoundTrip(r)
	})
}

func TestIssueLockAccountAliasesStayMasked(t *testing.T) {
	h := server(t, fake.Bindings())
	seen := make(chan apicontract.IssueLockArgs, 4)
	c := testClient(t, observeIssueLock(t, h, seen), nil)
	d, _ := toolDefinition("issue_lock")
	for _, input := range []string{
		`{"ID":1,"ACCOUNT":"alice@example.com","VENDOR":"google","HOST":"node-1"}`,
		`{"id":1,"account":"ignored@example.com","ACCOUNT":"alice@example.com","vendor":"google","host":"node-1"}`,
	} {
		if _, refused, err := c.Call(t.Context(), d, json.RawMessage(input)); err != nil || refused {
			t.Fatal("claim refused", err, refused)
		}
		got := <-seen
		if got.Account != "al*@ex*.com" || got.Vendor != "google" || got.Host != "node-1" {
			t.Fatal("case-insensitive fields changed or escaped masking", got)
		}
	}
	for _, input := range []string{`null`, `{} {}`, `{"id":1,"owner":"other"}`, `{"id":1,"account":1}`} {
		if _, _, err := c.Call(t.Context(), d, json.RawMessage(input)); err == nil || len(seen) != 0 {
			t.Fatal("invalid claim reached transport", err)
		}
	}
}
