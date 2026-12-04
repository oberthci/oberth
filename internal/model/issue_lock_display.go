package model

import "regexp"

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
	case "", "openai", "anthropic", "google", "other":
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
