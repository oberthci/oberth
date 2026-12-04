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
		// Tool arguments cannot replace the bridge's locally declared identity.
		args.Account, args.Vendor, args.Host = c.issueAccount, "", ""
	}
	if args.Account == "" {
		args.Account = c.issueAccount
	}
	mask, err := MaskIssueAccount(args.Account)
	if err != nil {
		return nil, err
	}
	args.Account = mask
	if args.Vendor == "" {
		var info struct{ Name string }
		_ = json.Unmarshal(wire.request.Metadata().Meta[apicontract.ClientInfoMeta], &info)
		args.Vendor = issueVendor(info.Name)
	}
	if args.Host == "" {
		host, _ := os.Hostname()
		args.Host = shortIssueHost(host)
	}
	return json.Marshal(args)
}

func issueVendor(name string) string {
	switch name = strings.ToLower(name); {
	case strings.Contains(name, "claude"), strings.Contains(name, "anthropic"):
		return "anthropic"
	case strings.Contains(name, "codex"), strings.Contains(name, "chatgpt"), strings.Contains(name, "openai"):
		return "openai"
	case strings.Contains(name, "gemini"), strings.Contains(name, "google"):
		return "google"
	default:
		return "other"
	}
}

func shortIssueHost(host string) string {
	host, _, _ = strings.Cut(host, ".")
	host = host[:min(len(host), 40)]
	if !(model.IssueLockDisplay{Host: host}).Valid() {
		return ""
	}
	return host
}
