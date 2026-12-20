package actor

import (
	"github.com/oberthci/oberth/internal/reponame"
	"slices"
	"strings"
)

type Actor struct {
	// Kind is authenticated key metadata used only for transport presence.
	Kind        string   `json:"-"`
	AuthMethod  string   `json:"auth_method"`
	Identity    string   `json:"identity"`
	Fingerprint string   `json:"fingerprint"`
	Admin       bool     `json:"admin"`
	Scope       []string `json:"scope"`
}

// Clone copies the actor's scope independently of the authenticated value.
func (a Actor) Clone() Actor {
	a.Scope = slices.Clone(a.Scope)
	return a
}

// RepositoryGrant represents an unrestricted actor grant as nil.
func (a Actor) RepositoryGrant() []string {
	if len(a.Scope) == 0 {
		return nil
	}
	return a.Scope
}

// CanTouchRepository reports repository visibility for an authenticated actor.
// An identified actor with empty scope can touch every repository. Scope entries
// name upstreams or exact repositories. Admin does not bypass scope. Names are canonical
// upstream/org/name values.
func (a Actor) CanTouchRepository(repository string) bool {
	if a.Identity == "" || a.AuthMethod == "" {
		return false
	}
	upstream, _, ok := strings.Cut(repository, "/")
	if !ok || upstream == "" {
		return false
	}
	return len(a.Scope) == 0 || slices.Contains(a.Scope, upstream) || slices.Contains(a.Scope, repository)
}

// PushOnly identifies the restricted lane authority class.
func (a Actor) PushOnly() bool { return slices.Contains(a.Scope, reponame.PushOnlyScope) }
