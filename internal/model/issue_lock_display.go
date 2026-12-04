package model

import "regexp"

// IssueLockDisplay is self-declared display text, never an authority or owner.
// Account contains only a mask. Empty fields keep older clients compatible.
type IssueLockDisplay struct {
	Vendor, Host, Account string
}

func (v IssueLockDisplay) Valid() bool {
	switch v.Vendor {
	case "", "openai", "anthropic", "google", "other":
	default:
		return false
	}
	return (v.Host == "" || regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9_-]{0,38}[A-Za-z0-9])?$`).MatchString(v.Host)) &&
		(v.Account == "" || ValidIssueAccountMask(v.Account))
}

// ValidIssueAccountMask checks the bounded mask shape, including a gap in both
// local part and domain. The original length is deliberately absent; only the
// client can enforce the half-visible rule against the original address.
func ValidIssueAccountMask(mask string) bool {
	if len(mask) > 40 {
		return false
	}
	return regexp.MustCompile(`^([A-Za-z0-9._%+-]{0,3}\*|[A-Za-z0-9._%+-]{3}\*[A-Za-z0-9._%+-]{1,2})@([A-Za-z0-9][A-Za-z0-9-]?)?\*\.[A-Za-z]{2,}$`).MatchString(mask)
}
