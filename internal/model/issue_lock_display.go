package model

import (
	"regexp"
	"strings"
)

// Compiled once; validation never modifies these expressions.
var (
	issueHostPattern        = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9_-]{0,38}[A-Za-z0-9])?$`)
	issueAccountMaskPattern = regexp.MustCompile(`^[a-z0-9._-]{0,3}\*[a-z0-9._-]{0,2}@[a-z0-9-]{0,2}\*\.[a-z]{2,10}$`)
)

// IssueLockDisplay is self-declared display text, never an authority or owner.
// Account contains only a mask. Empty fields keep older clients compatible.
type IssueLockDisplay struct {
	Vendor, Host, Account string
}

func (v IssueLockDisplay) Valid() bool {
	switch v.Vendor {
	case "", "chatgpt", "claude", "gemini", "other":
	default:
		return false
	}
	return (v.Host == "" || issueHostPattern.MatchString(v.Host)) &&
		(v.Account == "" || ValidIssueAccountMask(v.Account))
}

// ValidIssueAccountMask checks the bounded mask shape, including a gap in both
// local part and domain. The original length is deliberately absent; only the
// client can enforce the half-visible rule against the original address.
func ValidIssueAccountMask(mask string) bool {
	return len(mask) <= 24 && issueAccountMaskPattern.MatchString(mask)
}

// IssueAgentVendor uses the same fixed vocabulary for bridge locks and presence.
func IssueAgentVendor(name string) string {
	switch name = strings.ToLower(name); {
	case strings.Contains(name, "claude"), strings.Contains(name, "anthropic"):
		return "claude"
	case strings.Contains(name, "codex"), strings.Contains(name, "chatgpt"), strings.Contains(name, "openai"):
		return "chatgpt"
	case strings.Contains(name, "gemini"), strings.Contains(name, "google"), strings.Contains(name, "antigravity"):
		return "gemini"
	default:
		return "other"
	}
}

// LeaseVendor uses the CLI identity when no agent host has named itself.
func LeaseVendor(name string) string {
	if name == "" || name == "cli" {
		return "cli"
	}
	return IssueAgentVendor(name)
}
