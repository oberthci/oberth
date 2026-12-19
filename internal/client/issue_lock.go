package client

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Compiled once; account masking never modifies it.
var issueAccountPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z]{2,10}$`)

// MaskIssueAccount keeps at most half the local part: up to three leading
// characters, then up to two trailing ones. Each omitted span is one star.
// Already masked input stays masked; malformed input is never sent or echoed.
func MaskIssueAccount(account string) (string, error) {
	if account == "" || model.ValidIssueAccountMask(account) {
		return account, nil
	}
	if !issueAccountPattern.MatchString(account) {
		return "", issueAccountError()
	}
	local, domain, _ := strings.Cut(strings.ToLower(account), "@")
	leading := min(3, len(local)/2)
	trailing := min(2, len(local)/2-leading)
	name, _, _ := strings.Cut(domain, ".")
	visible := min(2, len(name)/2)
	mask := local[:leading] + "*" + local[len(local)-trailing:] + "@" + name[:visible] + "*" + domain[strings.LastIndex(domain, "."):]
	if !model.ValidIssueAccountMask(mask) {
		return "", issueAccountError()
	}
	return mask, nil
}

func issueAccountError() error {
	return publicerr.New(publicerr.InvalidInput, "Invalid issue display account.", "Supply an ASCII email address or a lowercase account mask of at most 24 characters with a 2–10 letter ending.", nil)
}

func (c *Client) issueLockInput(input json.RawMessage, wire rpcExchange) (json.RawMessage, error) {
	input = bytes.TrimSpace(input)
	if len(input) == 0 || input[0] != '{' {
		return nil, failure("bridge_input", nil)
	}
	// Typed decoding preserves JSON's case-insensitive, last-field-wins rule;
	// rebuilding only lowercase map entries could forward an unmasked alias.
	var args apicontract.IssueLockArgs
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if !json.Valid(input) || decoder.Decode(&args) != nil {
		return nil, failure("bridge_input", nil)
	}
	if wire.bridge {
		// Tool arguments cannot replace the bridge's locally declared host and account.
		args.Account, args.Host = c.issueAccount, ""
	}
	if args.Account == "" {
		args.Account = c.issueAccount
	}
	mask, err := MaskIssueAccount(args.Account)
	if err != nil {
		return nil, err
	}
	args.Account = mask
	if args.Host == "" {
		host, _ := os.Hostname()
		args.Host = shortIssueHost(host)
	}
	session, err := localIssueSession(args.Agent, args.Host, wire.bridge)
	if err != nil {
		return nil, err
	}
	args.Agent, args.Host = session.Agent, session.Host
	return json.Marshal(args)
}

func shortIssueHost(host string) string {
	host, _, _ = strings.Cut(host, ".")
	host = strings.Trim(host[:min(len(host), 40)], "-_")
	if !(model.IssueLockDisplay{Host: host}).Valid() {
		return ""
	}
	return host
}

// LocalIssueSession derives the same local session used by issue writes.
func LocalIssueSession(agent string) (model.IssueSession, error) {
	return localIssueSession(agent, "", false)
}

func localIssueSession(agent, host string, bridge bool) (model.IssueSession, error) {
	if bridge {
		// The bridge declares the host. Helpers sharing one bridge keep the agent
		// label each names, so their claims and writes stay apart (#2614).
		host = ""
	}
	if agent == "" {
		agent = os.Getenv("OBERTH_AGENT")
	}
	if host == "" {
		full, _ := os.Hostname()
		host = shortIssueHost(full)
	}
	session := model.IssueSession{Agent: agent, Host: host}
	if !session.Valid() {
		return session, publicerr.New(publicerr.InvalidInput, "Invalid issue session label.", "Set OBERTH_AGENT to at most 24 ASCII letters, digits, dots, hyphens or underscores.", nil)
	}
	return session, nil
}

func (c *Client) issueSessionInput(tool string, input json.RawMessage, wire rpcExchange) (json.RawMessage, error) {
	if tool != "issue_update" && tool != "issue_append" && tool != "issue_close" && tool != "issue_delete" {
		return input, nil
	}
	var fields map[string]json.RawMessage
	var declared struct{ Agent, Host string }
	if json.Unmarshal(input, &fields) != nil || fields == nil || json.Unmarshal(input, &declared) != nil {
		return input, nil
	}
	session, err := localIssueSession(declared.Agent, declared.Host, wire.bridge)
	if err != nil {
		return nil, err
	}
	for key := range fields {
		if strings.EqualFold(key, "agent") || strings.EqualFold(key, "host") {
			delete(fields, key)
		}
	}
	fields["agent"], _ = json.Marshal(session.Agent)
	fields["host"], _ = json.Marshal(session.Host)
	return json.Marshal(fields)
}

func (c *Client) prepareIssueInput(tool string, input json.RawMessage, wire rpcExchange) (json.RawMessage, error) {
	if tool == "issue_lock" {
		return c.issueLockInput(input, wire)
	}
	return c.issueSessionInput(tool, input, wire)
}
