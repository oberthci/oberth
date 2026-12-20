//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/testwait"
)

// Five admissions of the same published commit must all grant, including a
// healthy SSH exchange slower than the ordinary head wait and admission budget.
func TestDefaultGrantUsesLiveForgeProofAcrossSlowHandshakes(t *testing.T) {
	f := gittest.New(t)
	tree := f.Git(t, f.Work, "rev-parse", "HEAD^{tree}")
	tip := f.Commit
	for i := range 260 {
		tip = f.Git(t, f.Work, "commit-tree", tree, "-p", tip, "-m", fmt.Sprint(i))
	}
	f.Git(t, f.Work, "push", f.Bare, tip+":refs/heads/main")
	mode, log := filepath.Join(f.Root, "mode"), filepath.Join(f.Root, "reads")
	c := newGrantForge(t, f)
	s := app.Scope{Mode: admissioncontract.ModeInspect, Preparation: nativebinding.Preparation{Repository: gittest.Repository, File: ".oberth/build.yaml", Ref: sourcecontract.Ref{Name: "refs/heads/main", CommitSHA: tip, ObjectSHA: tip}}}
	g := stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: s.Repository, File: s.File, Step: "build", Path: "ci/private", DefaultBranchOnly: true}
	readProof := c.DefaultAncestor
	a, err := app.NewAuthority(app.AuthorityConfig{Namespace: "runs", ArgoNamespace: "argo", ServerNamespace: "oberth",
		Templates:     func(context.Context, string) (*wf.WorkflowTemplate, error) { return nil, nil },
		EnsureAccount: func(context.Context, string) error { return nil }, DefaultAncestor: func(ctx context.Context, at sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
			return readProof(ctx, at)
		}, Grants: func(context.Context, []string) (stateport.AuthoritySnapshot, error) {
			return stateport.AuthoritySnapshot{Grants: []stateport.GrantChange{g, g}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	granted, withheld := 0, 0
	// The full exchange exceeds the shim's ten-second dial plus ten-second handshake.
	for i, state := range []string{"healthy", "slow", "full", "healthy", "slow"} {
		t.Run(state, func(t *testing.T) {
			if err := os.WriteFile(mode, []byte(state), 0600); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(log)
			if i == 2 {
				readProof = func(ctx context.Context, at sourcecontract.Revision) (sourcecontract.Ref, bool, error) {
					// The proof starts with an expired caller budget once authority reaches it.
					expired, cancel := context.WithDeadline(ctx, time.Time{})
					defer cancel()
					return c.DefaultAncestor(expired, at)
				}
				defer func() { readProof = c.DefaultAncestor }()
			}
			q, _, err := a.Load(t.Context(), s)
			if len(q.Grants) != 0 && q.Grants[0].State == admissioncontract.StateVerified {
				granted++
			} else {
				withheld++
			}
			// Also wait in the removal control: an old caller deadline must not
			// let the next admission share this fixture's still-running read.
			waitForgeAnswer(t, log, strings.Count(string(before), "answered\n")+1)
			checkForgeConditionalGrant(t, q, err, "")
			after, _ := os.ReadFile(log)
			if strings.Count(string(after), "read\n")-strings.Count(string(before), "read\n") != 1 {
				t.Fatal("conditional proof did not make exactly one forge read", string(after))
			}
		})
	}
	t.Logf("same commit and published head: %d granted, %d withheld", granted, withheld)
	if granted != 5 || withheld != 0 {
		t.Errorf("healthy forge must grant 5/5 admissions; got %d granted, %d withheld", granted, withheld)
	}
	checkGrantForgeFailuresAndHistory(t, a, f, s)
}

func checkGrantForgeFailuresAndHistory(t *testing.T, a *app.AuthorityReader, f *gittest.Fixture, s app.Scope) {
	t.Helper()
	mode := filepath.Join(f.Root, "mode")
	// An actual failed read still withholds, even after successful proofs.
	if err := os.WriteFile(mode, []byte("error"), 0600); err != nil {
		t.Fatal(err)
	}
	q, _, err := a.Load(t.Context(), s)
	checkForgeConditionalGrant(t, q, err, admissioncontract.CredentialUnverifiedReason)
	// An ancestor beyond typical API pages/depths remains eligible. The native
	// Git reader checks the full graph, with no paginated forge ancestry API.
	if err := os.WriteFile(mode, []byte("healthy"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Ref.CommitSHA, s.Ref.ObjectSHA = f.Commit, f.Commit
	q, _, err = a.Load(t.Context(), s)
	checkForgeConditionalGrant(t, q, err, "")
	s.Ref.Name = "refs/heads/topic"
	q, _, err = a.Load(t.Context(), s)
	checkForgeConditionalGrant(t, q, err, admissioncontract.CredentialWithheldReason)
}

func waitForgeAnswer(t *testing.T, log string, want int) {
	t.Helper()
	until := time.After(30 * time.Second)
	for {
		data, err := os.ReadFile(log)
		if err == nil && strings.Count(string(data), "answered\n") >= want {
			return
		}
		select {
		case <-until:
			t.Fatal("healthy forge did not finish its read")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func checkForgeConditionalGrant(t *testing.T, q admissioncontract.PrepareRequest, err error, reason string) {
	t.Helper()
	if err != nil || len(q.Grants) != 2 || q.Grants[0].WithheldReason != reason || q.Grants[0] != q.Grants[1] {
		t.Fatal("live forge proof changed the conditional grants", q.Grants, err)
	}
	state := admissioncontract.StateVerified
	if reason != "" {
		state = admissioncontract.StateUnknown
	}
	if q.Grants[0].State != state {
		t.Fatal("live forge proof did not fail closed", q.Grants)
	}
}

func newGrantForge(t *testing.T, f *gittest.Fixture) *gitcache.Cache {
	t.Helper()
	mode, log := filepath.Join(f.Root, "mode"), filepath.Join(f.Root, "reads")
	binary := filepath.Join(f.Root, "forge-git")
	script := fmt.Sprintf(`#!/bin/sh
for arg do
 if [ "$arg" = ls-remote ]; then
  echo read >> '%s'
  case "$(cat '%s' 2>/dev/null)" in
   error) echo 'forge read interrupted' >&2; exit 128 ;;
   slow) sleep 4 ;;
   full) sleep 21 ;;
  esac
  '%s' "$@"
  result=$?
  echo answered >> '%s'
  exit "$result"
 fi
done
exec '%s' "$@"
`, log, mode, f.Binary, log, f.Binary)
	if err := testwait.WriteExecutable(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	hook, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(f.Root, "cache"), Scratch: filepath.Join(f.Root, "scratch"), Binary: binary, HookBinary: hook,
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{RepositoryID: 1, URL: f.Bare, DefaultBranch: "refs/heads/main"}, nil
		}, LiveOwners: func(context.Context, string) (gitcache.OwnerPage, error) { return gitcache.OwnerPage{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	return c
}
