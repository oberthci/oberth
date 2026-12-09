package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestStackedKeyProbeKeepsSelectedIdentity(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"repository", "upstream"} {
		for _, typed := range []bool{false, true} {
			t.Run(source+"/"+map[bool]string{false: "headline", true: "typed"}[typed], func(t *testing.T) {
				checkSelectedKeyProbe(t, source, typed)
			})
		}
	}
}

func selectedKeyProbeFixture(t *testing.T, source string) (serverAdministration, stateport.Repository, apicontract.RepositoryIdentity) {
	t.Helper()
	a, r, _ := repositoryKeyFixture(t)
	if source == "repository" {
		if _, err := changeRepositoryIdentity(t, a, r, "create"); err != nil {
			t.Fatal(err)
		}
	}
	identity, err := a.RepositoryIdentity(t.Context(), r, "")
	if err != nil || identity.Fingerprint == "" || identity.PublicKey != "" {
		t.Fatal("identity read lost fingerprint or exposed key", identity, err)
	}
	if err := os.MkdirAll(filepath.Dir(a.pinsPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.pinsPath(), []byte("pins"), 0600); err != nil {
		t.Fatal(err)
	}
	return a, r, identity
}

func checkSelectedKeyProbe(t *testing.T, source string, typed bool) {
	t.Helper()
	a, r, identity := selectedKeyProbeFixture(t, source)
	a.owner.checks = &app.Checks{Deadline: context.WithTimeout, Git: keyProbeGit{read: func(context.Context, string, string) (gitport.Ref, error) {
		if typed {
			return gitport.Ref{}, &gitport.UnavailableError{Op: "forge", Cause: errors.New("private child diagnostics"), DeniedKey: identity.Fingerprint}
		}
		return gitport.Ref{}, errors.New(gitssh.ReasonIdentityRefused + "\nprivate child diagnostics")
	}}}
	problem := publicerr.Classify(a.ProbeRepository(t.Context(), r))
	want := forgeKeyRefusedReason
	if typed && source == "repository" {
		want = gitport.ForgeDeniedReason
	}
	if problem == nil || problem.Reason() != want || upstreamProbeStatusReason(problem) != want || !strings.Contains(strings.Join(problem.Context, "\n"), identity.Fingerprint) {
		t.Fatal("probe lost selected identity or refusal", problem)
	}
	if want == forgeKeyRefusedReason && !strings.Contains(problem.Remedy(), "Add this public key on forge.oberth.ci") {
		t.Fatal("upstream refusal lost forge remedy", problem)
	}
	if strings.Contains(problem.Error(), "private child diagnostics") {
		t.Fatal("private probe diagnostics escaped")
	}
}
