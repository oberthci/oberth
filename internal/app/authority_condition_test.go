package app

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type grantConditionCase struct {
	name, ref, head, reason                                   string
	reachable, offline, missingReader, unconditional, release bool
}

func TestDefaultBranchOnlyGrantRequiresFreshProof(t *testing.T) {
	t.Parallel()
	for _, tc := range []grantConditionCase{
		{name: "default branch", reachable: true},
		{name: "older reachable commit", head: strings.Repeat("b", 40), reachable: true},
		{name: "branch at same commit", ref: "refs/heads/topic", reachable: true, reason: "grant requires the default branch"},
		{name: "tag at same commit", ref: "refs/tags/v1.2.3", reachable: true, reason: "grant requires the default branch"},
		{name: "rewritten history", reason: "grant commit is outside default history"},
		{name: "forge unavailable", offline: true, reason: "grant default head is unavailable"},
		{name: "unknown head", head: "unknown", reason: "grant default head is unavailable"},
		{name: "missing reader", missingReader: true, reason: "grant default head is unavailable"},
		{name: "unconditional branch", ref: "refs/heads/topic", offline: true, unconditional: true},
		{name: "unconditional release", ref: "refs/tags/v1.2.3", offline: true, unconditional: true, release: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exerciseGrantCondition(t, tc)
		})
	}
}

func exerciseGrantCondition(t *testing.T, tc grantConditionCase) {
	t.Helper()
	s := Scope{Mode: admissioncontract.ModeSubmit, Preparation: nativebinding.Preparation{Repository: "origin/team/widget", File: ".oberth/build.yaml", Release: tc.release}}
	s.Ref = sourcecontract.Ref{Name: cmp.Or(tc.ref, "refs/heads/main"), CommitSHA: strings.Repeat("a", 40), ObjectSHA: strings.Repeat("a", 40)}
	if tc.release {
		s.File = ".oberth/release.yaml"
	}
	g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: s.Repository, File: s.File, Step: "build", Path: "ci/private", DefaultBranchOnly: !tc.unconditional}
	reads, accounts := 0, 0
	a := AuthorityReader{config: AuthorityConfig{Namespace: "runs", Grants: func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
		return stateport.AuthoritySnapshot{Revision: 1, Grants: []stateport.GrantChange{g, g}}, nil
	}, EnsureAccount: func(context.Context, string) error { accounts++; return nil }}}
	a.config.DefaultAncestor = func(_ context.Context, at sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
		reads++
		if at.Repository != s.Repository || at.Commit != s.Ref.CommitSHA {
			t.Fatal("wrong ancestry input", at)
		}
		if tc.offline {
			return sourcecontract.Ref{}, false, errors.New("unreachable")
		}
		sha := cmp.Or(tc.head, s.Ref.CommitSHA)
		return sourcecontract.Ref{Name: "refs/heads/main", CommitSHA: sha, ObjectSHA: sha}, tc.reachable, nil
	}
	if tc.missingReader {
		a.config.DefaultAncestor = nil
	}
	q, _, err := a.Load(t.Context(), s)
	checkConditionalGrant(t, q, err, tc.reason)
	if (accounts > 0) != (tc.reason == "") {
		t.Fatal("refused grant prepared an account", accounts, err)
	}
	wantReads := 1
	if tc.unconditional || tc.missingReader {
		wantReads = 0
	}
	if reads != wantReads {
		t.Fatal("wrong number of fresh reads", reads, wantReads)
	}
}

func checkConditionalGrant(t *testing.T, q admissioncontract.PrepareRequest, err error, reason string) {
	t.Helper()
	if reason == "" {
		if err != nil || len(q.Grants) != 2 || q.Grants[0].Path != "ci/private" {
			t.Fatal("grant was not delivered", q.Grants, err)
		}
		return
	}
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Reason() != reason || len(q.Grants) != 0 {
		t.Fatal("conditional grant was not refused before credentials", q.Grants, err)
	}
	if publicerr.CheckMessage(refusal.Reason(), 40) != nil || publicerr.CheckMessage(refusal.Remedy(), 120) != nil {
		t.Fatal("conditional grant message is too long", err)
	}
}

func TestInactiveConditionalGrantDoesNotRestrictRelease(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*stateport.GrantChange)
	}{
		{"other file", func(g *stateport.GrantChange) { g.File = ".oberth/build.yaml" }},
		{"other repository", func(g *stateport.GrantChange) { g.Repository = "origin/team/other" }},
		{"revoked", func(g *stateport.GrantChange) { g.Revoke = true }},
		{"dismissed", func(g *stateport.GrantChange) { g.Dismiss = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: "origin/team/widget", File: ".oberth/release.yaml", Step: "build", Path: "ci/private", DefaultBranchOnly: true}
			tc.change(&g)
			a := AuthorityReader{config: AuthorityConfig{Namespace: "runs", Grants: func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
				return stateport.AuthoritySnapshot{Grants: []stateport.GrantChange{g}}, nil
			}, DefaultAncestor: func(context.Context, sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
				t.Fatal("inactive grant caused a forge read")
				return sourcecontract.Ref{}, false, nil
			}}}
			q, _, err := a.Load(t.Context(), Scope{Mode: admissioncontract.ModeInspect, Preparation: nativebinding.Preparation{Repository: "origin/team/widget", File: ".oberth/release.yaml", Release: true}})
			if err != nil || len(q.Grants) != 0 {
				t.Fatal("inactive condition restricted release", q.Grants, err)
			}
		})
	}
}
