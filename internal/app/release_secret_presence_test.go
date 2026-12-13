package app

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestReleaseSecretPreflightUsesMetadataAndFailsClosed(t *testing.T) {
	for _, mode := range []admissioncontract.Mode{admissioncontract.ModeInspect, admissioncontract.ModeSubmit} {
		for _, which := range []string{"present", "absent", "error", "no-reader", "ci"} {
			t.Run(string(mode)+"/"+which, func(t *testing.T) { checkReleaseSecretPresence(t, mode, which) })
		}
	}
}
func checkReleaseSecretPresence(t *testing.T, mode admissioncontract.Mode, which string) {
	t.Helper()

	scope := Scope{Mode: mode, Preparation: nativebinding.Preparation{Repository: "forge/org/repo", File: ".oberth/release.yaml", Release: which != "ci"}}
	g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: scope.Repository, File: scope.File, Step: "release-images-pushed", Path: "oberth/data/release/registry-key"}
	reads := 0
	a := AuthorityReader{config: AuthorityConfig{Namespace: "ci", Grants: func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
		return stateport.AuthoritySnapshot{Grants: []stateport.GrantChange{g}}, nil
	}, EnsureAccount: func(context.Context, string) error { return nil }}}
	a.config.SecretPresent = func(_ context.Context, account, path string) (bool, error) {
		reads++
		expected, err := identityname.Name(identityname.Key{Repository: g.Repository, File: g.File, Step: g.Step}, identityname.Step)
		if err != nil || account != expected || path != g.Path {
			t.Fatal("wrong metadata scope", err)
		}
		if which == "error" {
			return true, errors.New("fixture transport detail")
		}
		return which == "present", nil
	}
	if which == "no-reader" {
		a.config.SecretPresent = nil
	}
	q, p, err := a.Load(t.Context(), scope)
	if err != nil || len(q.Grants) != 1 {
		t.Fatal("preflight authority failed", err)
	}
	if reads != 0 {
		t.Fatal("authority snapshot eagerly looked up secret values")
	}
	if which == "ci" {
		return
	}
	present, err := p.SecretPresent(t.Context(), q.Grants[0])
	if present != map[string]bool{"present": true, "error": true}[which] {
		t.Fatal("wrong metadata presence result")
	}
	if (err != nil) != map[string]bool{"error": true, "no-reader": true}[which] {
		t.Fatal("metadata error was lost")
	}
}
