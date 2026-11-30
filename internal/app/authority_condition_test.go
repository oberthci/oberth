package app

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type grantConditionCase struct {
	name, ref, head, headName, reason                         string
	reachable, offline, missingReader, unconditional, release bool
	partialError                                              error
}

func TestDefaultBranchOnlyGrantRequiresFreshProof(t *testing.T) {
	t.Parallel()
	for _, tc := range []grantConditionCase{
		{name: "default branch", reachable: true},
		{name: "older reachable commit", head: strings.Repeat("b", 40), reachable: true},
		{name: "branch at same commit", ref: "refs/heads/topic", reachable: true, reason: admissioncontract.CredentialWithheldReason},
		{name: "tag at same commit", ref: "refs/tags/v1.2.3", reachable: true, reason: admissioncontract.CredentialWithheldReason},
		{name: "rewritten history", reason: admissioncontract.CredentialWithheldReason},
		{name: "forge unavailable", offline: true, reason: admissioncontract.CredentialUnverifiedReason},
		{name: "partial proof with error", reachable: true, partialError: errors.New("ancestry read interrupted"), reason: admissioncontract.CredentialUnverifiedReason},
		{name: "unknown head", head: "unknown", reachable: true, reason: admissioncontract.CredentialUnverifiedReason},
		{name: "abbreviated head", head: strings.Repeat("a", 12), reachable: true, reason: admissioncontract.CredentialUnverifiedReason},
		{name: "missing reader", missingReader: true, reason: admissioncontract.CredentialUnverifiedReason},
		{name: "short requested ref", ref: "main", reachable: true, reason: admissioncontract.CredentialUnverifiedReason},
		{name: "short proof ref", headName: "main", reachable: true, reason: admissioncontract.CredentialUnverifiedReason},
		{name: "different default name", headName: "refs/heads/trunk", reachable: true, reason: admissioncontract.CredentialWithheldReason},
		{name: "tag is not a default head", headName: "refs/tags/main", ref: "refs/tags/main", reachable: true, reason: admissioncontract.CredentialUnverifiedReason},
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
		return sourcecontract.Ref{Name: cmp.Or(tc.headName, "refs/heads/main"), CommitSHA: sha, ObjectSHA: sha}, tc.reachable, tc.partialError
	}
	if tc.missingReader {
		a.config.DefaultAncestor = nil
	}
	q, _, err := a.Load(t.Context(), s)
	checkConditionalGrant(t, q, err, tc.reason)
	wantAccounts := 2
	if tc.reason != "" {
		wantAccounts = 1
	}
	if accounts != wantAccounts {
		t.Fatal("withheld grant prepared a credential account", accounts, err)
	}
	wantReads := 1
	if tc.unconditional || tc.missingReader || s.Ref.Validate() != nil {
		wantReads = 0
	}
	if reads != wantReads {
		t.Fatal("wrong number of fresh reads", reads, wantReads)
	}
}

func checkConditionalGrant(t *testing.T, q admissioncontract.PrepareRequest, err error, reason string) {
	t.Helper()
	if err != nil || len(q.Grants) != 2 || q.Grants[0].Path != "ci/private" {
		t.Fatal("approved grant was lost or refused", q.Grants, err)
	}
	wantState := admissioncontract.StateVerified
	if reason != "" {
		wantState = admissioncontract.StateUnknown
	}
	if q.Grants[0].State != wantState || q.Grants[0].WithheldReason != reason || q.Grants[0] != q.Grants[1] {
		t.Fatal("grant condition did not withhold credential", q.Grants)
	}
	if reason != "" && publicerr.CheckMessage(reason, 40) != nil {
		t.Fatal("withheld reason is too long", reason)
	}
}

// Reproduce five admissions of one published commit. An interrupted read is
// uncertainty, not a different answer about the unchanged branch or ancestry.
func TestDefaultBranchProofAcrossTransientForgeReads(t *testing.T) {
	t.Parallel()
	for i, offline := range []bool{false, true, true, false, true} {
		t.Run(string(rune('1'+i)), func(t *testing.T) {
			reason := ""
			if offline {
				reason = admissioncontract.CredentialUnverifiedReason
			}
			exerciseGrantCondition(t, grantConditionCase{reachable: true, offline: offline, reason: reason})
		})
	}
}

func TestDefaultBranchProofSharesAdmissionDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		deadline, _ := ctx.Deadline()
		sha := strings.Repeat("a", 40)
		s := Scope{Mode: admissioncontract.ModeInspect, Preparation: nativebinding.Preparation{Repository: "origin/team/widget", File: ".oberth/build.yaml", Ref: sourcecontract.Ref{Name: "refs/heads/main", CommitSHA: sha, ObjectSHA: sha}}}
		reads := 0
		a := AuthorityReader{config: AuthorityConfig{Namespace: "runs", Grants: func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
			<-time.After(900 * time.Millisecond)
			g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: s.Repository, File: s.File, Step: "build", Path: "ci/private", DefaultBranchOnly: true}
			return stateport.AuthoritySnapshot{Grants: []stateport.GrantChange{g, g}}, nil
		}, DefaultAncestor: func(read context.Context, _ sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
			reads++
			if got, ok := read.Deadline(); !ok || !got.Equal(deadline) {
				t.Fatal("proof detached from admission deadline", got, ok)
			}
			<-read.Done()
			return sourcecontract.Ref{}, false, read.Err()
		}}}
		q, _, err := a.Load(ctx, s)
		checkConditionalGrant(t, q, err, admissioncontract.CredentialUnverifiedReason)
		if reads != 1 || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatal("deadline caused an extra read or was ignored", reads, ctx.Err())
		}
	})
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
