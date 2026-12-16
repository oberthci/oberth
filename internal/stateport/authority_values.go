package stateport

import (
	"encoding/json"
	"time"
)

// IdentityRegistration binds all public identity material in one audited commit.
type IdentityRegistration struct {
	Key        Key
	Credential *Credential
	SPKI       string
	// Record is what was issued with SPKI; nil without a certificate.
	Record *CertificateRecord
}

// CertificateRecord is what the server last issued for a key: the clientcert.Digest of the
// current certificate, empty for the installer's own administrator certificate, and the
// lifetime it was issued for. Self-renewal keeps at most that lifetime.
type CertificateRecord struct {
	Certificate string
	TTL         time.Duration
}

// InstallAdminTTL is the lifetime of the installer's administrator certificate (one year)
// as its record keeps it; self-renewal of that identity keeps at most this lifetime.
const InstallAdminTTL = 365 * 24 * time.Hour

type KeyReplacement struct{ Previous, Replacement string }
type Upstream struct {
	Name, Org, Kind, BaseURL, KeyName string
	Removed                           bool
}

// GrantKind is part of an exact authority tuple, never inferred from its path.
type GrantKind string

const (
	GrantStorePath       GrantKind = "store_path"
	GrantSecret          GrantKind = "secret"
	GrantConfigMap       GrantKind = "configmap"
	GrantImagePull       GrantKind = "image_pull_secret"
	GrantPVC             GrantKind = "pvc"
	GrantDevice          GrantKind = "device"
	GrantAudience        GrantKind = "identity"
	GrantCapability      GrantKind = "capability"
	GrantSourcePin       GrantKind = "source-pin"
	GrantReleaseRerun    GrantKind = "release-rerun"
	GrantReleaseIdentity GrantKind = "release-identity"
)

// DelegatesRelease identifies service authority that never becomes a step credential.
func (k GrantKind) DelegatesRelease() bool {
	return k == GrantReleaseRerun || k == GrantReleaseIdentity
}

func (k GrantKind) Valid() bool {
	switch k {
	case GrantStorePath, GrantSecret, GrantConfigMap, GrantImagePull, GrantPVC, GrantDevice, GrantAudience, GrantCapability, GrantSourcePin, GrantReleaseRerun, GrantReleaseIdentity:
		return true
	}
	return false
}

type GrantChange struct {
	Kind                               GrantKind
	Repository, File, Step, Path, Tier string
	Capability                         json.RawMessage
	Revoke, Dismiss                    bool
	DefaultBranchOnly                  bool `json:"default_branch_only,omitempty"`
}

// AuthoritySnapshot contains one committed generation. Callers publish the whole
// value; they never merge separate reads into a wider effective authority view.
type AuthoritySnapshot struct {
	Revision int64
	Grants   []GrantChange
}

func (g GrantChange) Clone() GrantChange {
	g.Capability = append(json.RawMessage(nil), g.Capability...)
	return g
}
func (v AuthoritySnapshot) Clone() AuthoritySnapshot {
	out := AuthoritySnapshot{Revision: v.Revision, Grants: make([]GrantChange, 0, len(v.Grants))}
	for _, g := range v.Grants {
		out.Grants = append(out.Grants, g.Clone())
	}
	return out
}

// GrantDismissalRefusal describes the pending-only authority mutation.
func GrantDismissalRefusal() (string, string) {
	return "Only pending requests can be dismissed.", "Use oberth access revoke for an approved or revoked grant."
}
