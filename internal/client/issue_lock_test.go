package client

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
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
			host, err := os.Hostname()
			if err != nil {
				t.Fatal(err)
			}
			mask, _ := MaskIssueAccount(account)
			for i, request := range issueLockBridgeRequests(host) {
				checkIssueLockBridgeRequest(t, p, bridgeLockExpectation{request: request, mask: mask, id: i + 1}, seen)
			}
		})
	}
}

type issueLockBridgeRequest struct {
	input, host, agent string
	refused            bool
}

func issueLockBridgeRequests(host string) []issueLockBridgeRequest {
	return []issueLockBridgeRequest{
		{input: `{"id":1,"account":"ceo@bigcorp.com","host":"node-a","vendor":"chatgpt","agent":"helper-a"}`, host: "node-a", agent: "helper-a"},
		{input: `{"id":1,"ACCOUNT":"ceo@bigcorp.com","HOST":"node-b","VENDOR":"chatgpt"}`, host: "node-b"},
		{input: `{"id":1,"account":"invalid","vendor":"chatgpt"}`, host: shortIssueHost(host)},
		{input: `{"id":1,"host":"/tmp/forged","vendor":"chatgpt"}`, refused: true},
	}
}

type bridgeLockExpectation struct {
	request issueLockBridgeRequest
	mask    string
	id      int
}

func checkIssueLockBridgeRequest(t *testing.T, p *bridgePeer, expected bridgeLockExpectation, seen <-chan apicontract.IssueLockArgs) {
	t.Helper()
	requestID, _ := json.Marshal(expected.id)
	p.send(expected.id, "tools/call", map[string]any{"name": "issue_lock", "arguments": json.RawMessage(expected.request.input),
		"_meta": map[string]any{apicontract.ClientInfoMeta: map[string]string{"name": "Claude Code", "version": "1"}}})
	frame := p.frame()
	_, refused, _, err := apicontract.ToolPayloadForID(frame, requestID)
	if err != nil || refused != expected.request.refused {
		t.Fatal("bridge claim", err, refused, string(frame))
	}
	if refused {
		if len(seen) != 0 {
			t.Fatal("invalid host was forwarded")
		}
		return
	}
	got := <-seen
	assertBridgeIssueLockDisplay(t, got, expected.mask, expected.request.host)
	if expected.request.agent != "" && got.Agent != expected.request.agent {
		t.Fatal("bridge dropped the agent label", got.Agent)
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
	for name, vendor := range map[string]string{"Claude Code": "claude", "Anthropic": "claude",
		"codex-mcp-client": "chatgpt", "ChatGPT": "chatgpt", "OpenAI": "chatgpt",
		"Gemini CLI": "gemini", "Google": "gemini", "unrecognized": "other", "": "other"} {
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

func TestShortIssueHostSeparators(t *testing.T) {
	for _, tc := range []struct{ name, host, want string }{
		{"production pod", "run-9dcc084828a3a1ca3ad61444f8a25d31-go-3403090644", "run-9dcc084828a3a1ca3ad61444f8a25d31-go"},
		{"63 byte pod", "run-9dcc084828a3a1ca3ad61444f8a25d31-go-" + strings.Repeat("1", 23), "run-9dcc084828a3a1ca3ad61444f8a25d31-go"},
		{"underscore cut", strings.Repeat("a", 39) + "_suffix", strings.Repeat("a", 39)},
		{"repeated separators", strings.Repeat("a", 37) + "-_-suffix", strings.Repeat("a", 37)},
		{"leading and trailing", "-_Node_2-_.internal", "Node_2"},
		{"only separators", "-__-", ""},
		{"empty", "", ""},
		{"invalid interior", "node/name", ""},
		{"invalid suffix", "node\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := shortIssueHost(tc.host)
			if got != tc.want || !(model.IssueLockDisplay{Host: got}).Valid() {
				t.Fatalf("shortIssueHost(%q) = %q; want valid label %q", tc.host, got, tc.want)
			}
		})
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
	if cli.Account != "al*@ex*.com" || strings.Contains(cli.Host, ".") {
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
	if bridge.Account != cli.Account || bridge.Host != cli.Host {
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
		`{"ID":1,"ACCOUNT":"alice@example.com","HOST":"node-1"}`,
		`{"id":1,"account":"ignored@example.com","ACCOUNT":"alice@example.com","host":"node-1"}`,
	} {
		if _, refused, err := c.Call(t.Context(), d, json.RawMessage(input)); err != nil || refused {
			t.Fatal("claim refused", err, refused)
		}
		got := <-seen
		if got.Account != "al*@ex*.com" || got.Host != "node-1" {
			t.Fatal("case-insensitive fields changed or escaped masking", got)
		}
	}
	for _, input := range []string{`null`, `{} {}`, `{"id":1,"owner":"other"}`, `{"id":1,"account":1}`} {
		if _, _, err := c.Call(t.Context(), d, json.RawMessage(input)); err == nil || len(seen) != 0 {
			t.Fatal("invalid claim reached transport", err)
		}
	}
}

func TestIssueSessionEnvironmentOnEveryWrite(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "lane-1")
	h := server(t, fake.Bindings())
	seen := make(chan map[string]any, 4)
	c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		request := readBridgeRequest(r)
		var params struct{ Arguments map[string]any }
		if err := json.Unmarshal(request.Params, &params); err != nil {
			t.Fatal(err)
		}
		seen <- params.Arguments
		return handlerTransport(h).RoundTrip(r)
	}), nil)
	for _, tool := range []string{"issue_lock", "issue_update", "issue_append", "issue_close", "issue_delete"} {
		d, _ := toolDefinition(tool)
		input := `{"id":1}`
		if tool == "issue_append" {
			input = `{"id":1,"text":"note"}`
		}
		_, _, err := c.Call(t.Context(), d, json.RawMessage(input))
		if err != nil {
			t.Fatal(err)
		}
		args := <-seen
		if args["agent"] != "lane-1" || (tool == "issue_append") != (args["host"] == "") {
			t.Fatal("session missing on", tool, args)
		}
	}
	t.Setenv("OBERTH_AGENT", "invalid label")
	d, _ := toolDefinition("issue_lock")
	_, _, err := c.Call(t.Context(), d, json.RawMessage(`{"id":1}`))
	if err == nil || len(seen) != 0 {
		t.Fatal("invalid session reached transport")
	}
}

func TestIssueLeaseBridgeEndsOnceAndCLIStaysIndependent(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "lane-ct")
	h := server(t, fake.Bindings())
	var seen []rpcRequest
	var mu sync.Mutex
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		wire := readBridgeRequest(r)
		mu.Lock()
		seen = append(seen, wire)
		mu.Unlock()
		return handlerTransport(h).RoundTrip(r)
	}))
	p := newBridgePeer(t, cfg)
	p.send("ping", "ping", nil)
	p.frame()
	_ = p.input.Close()
	if err := <-p.done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[1].Method != apicontract.SessionEndMethod || len(seen[1].ID) != 0 {
		t.Fatal("bridge close notice absent or repeated", seen)
	}
	var ref, agent string
	_ = json.Unmarshal(seen[0].Metadata().Meta[apicontract.LeaseSessionMeta], &ref)
	_ = json.Unmarshal(seen[0].Metadata().Meta[apicontract.ClientAgentMeta], &agent)
	if len(ref) < 16 || agent != "lane-ct" || !bytes.Equal(seen[0].Metadata().Meta[apicontract.LeaseSessionMeta], seen[1].Metadata().Meta[apicontract.LeaseSessionMeta]) {
		t.Fatal("bridge lifecycle lost local identity")
	}
	var cliCalls int
	c, err := New(Config{Options: Options{URL: "https://example.test"}, Transport: roundTrip(func(*http.Request) (*http.Response, error) { cliCalls++; return nil, io.EOF })})
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	c.Close()
	if cliCalls != 0 {
		t.Fatal("ordinary CLI close ended a bridge lease")
	}
}

func assertBridgeIssueLockDisplay(t *testing.T, got apicontract.IssueLockArgs, mask, host string) {
	t.Helper()
	raw, _ := json.Marshal(got)
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if got.Account != mask || got.Host != host || fields["vendor"] != "chatgpt" {
		t.Fatal("tool arguments overrode bridge identity", got)
	}
}

func TestStandaloneCLICarriesAgentWithoutOpeningSession(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "lane")
	h := server(t, fake.Bindings())
	seen := 0
	c, err := New(Config{Options: Options{URL: "https://example.test"}, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		wire := readBridgeRequest(r)
		var agent, host string
		_ = json.Unmarshal(wire.Metadata().Meta[apicontract.ClientAgentMeta], &agent)
		_ = json.Unmarshal(wire.Metadata().Meta[apicontract.ClientHostMeta], &host)
		if agent != "lane" || host == "" || len(wire.Metadata().Meta[apicontract.LeaseSessionMeta]) != 0 {
			t.Fatal("CLI identity/session", wire.Metadata())
		}
		seen++
		return handlerTransport(h).RoundTrip(r)
	})})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := toolDefinition("issue_list")
	if _, _, err := c.Call(t.Context(), d, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if seen != 1 {
		t.Fatalf("CLI requests: %d, want one", seen)
	}
}
