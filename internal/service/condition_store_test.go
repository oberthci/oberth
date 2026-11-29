package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/workflowpolicy"
)

func TestConditionedValueExistsOnlyInDefaultStoreAccount(t *testing.T) {
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret, DefaultBranchOnly: true})
	if _, err := execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	if _, err := putSecret(t, p, q, []byte("private-condition-value")); err != nil {
		t.Fatal(err)
	}
	ordinary := secretAccountFor(t, q, identityname.StepCI)
	conditioned := secretAccountFor(t, q, identityname.StepCIDefault)
	if f.backend.Resources[storedPath(ordinary, q.Secret)] != nil || f.backend.Resources[storedPath(conditioned, q.Secret)] == nil {
		t.Fatal("conditioned value escaped its separate store account")
	}
	q.Secret = "ordinary/sibling"
	approveSecret(t, p, q)
	if _, err := putSecret(t, p, q, []byte("ordinary-value")); err != nil {
		t.Fatal(err)
	}
	for _, account := range []string{ordinary, conditioned} {
		if f.backend.Resources[storedPath(account, q.Secret)] == nil {
			t.Fatal("approved sibling unavailable to account")
		}
	}
}

func TestConditionChangeRequiresRevokeAndErasesEveryAccount(t *testing.T) {
	for _, initial := range []bool{false, true} {
		p := people(t)
		f := attachRevokeStore(t, p)
		q := secretTarget()
		allow := apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret, DefaultBranchOnly: initial}
		call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), allow)
		if _, err := execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
		if _, err := putSecret(t, p, q, []byte("condition-transition")); err != nil {
			t.Fatal(err)
		}
		allow.DefaultBranchOnly = !initial
		call, err = p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), allow)
		_, err = execute(t.Context(), call, err)
		if err == nil || !strings.Contains(err.Error(), "condition would change") {
			t.Fatal("condition silently changed", err)
		}
		if _, err := revokeSecret(t, p, q); err != nil {
			t.Fatal(err)
		}
		call, err = p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), allow)
		if _, err := execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []identityname.Kind{identityname.StepCI, identityname.Step, identityname.StepCIDefault} {
			if f.backend.Resources[storedPath(secretAccountFor(t, q, kind), q.Secret)] != nil {
				t.Fatal("condition change retained an old value")
			}
		}
	}
}

func TestConditionedReleaseGrantRefused(t *testing.T) {
	p := people(t)
	p.f.c.People.ReleaseRoutes = workflowpolicy.ReleaseRoutes{repository: {{Pattern: "ship-*", File: ".oberth/release.yaml"}}}
	p.f.restart(t)
	for _, identity := range []bool{false, true} {
		q := apicontract.AccessAllowArgs{Repo: repository, Workflow: ".oberth/release.yaml", Step: "publish", Secret: "registry/publish", DefaultBranchOnly: true}
		if identity {
			q.Kind, q.Secret, q.Audience = "identity", "identity", "publisher"
		}
		call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), q)
		if call != nil || err == nil || !strings.Contains(err.Error(), "release workflows") {
			t.Fatal("permanently withheld release grant accepted", err)
		}
		problem := publicerr.Classify(err)
		if len(problem.Reason()) > 80 || len(problem.Remedy()) > 120 {
			t.Fatal("condition refusal exceeds message bounds")
		}
	}
}

func TestConditionedRegrantWaitsForFailedRevokeCleanup(t *testing.T) {
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	approveSecret(t, p, q)
	if _, err := putSecret(t, p, q, []byte("old-ordinary-value")); err != nil {
		t.Fatal(err)
	}
	ordinary := storedPath(secretAccountFor(t, q, identityname.StepCI), q.Secret)
	f.backend.Fail = ordinary
	if _, err := revokeSecret(t, p, q); err == nil {
		t.Fatal("failed revoke cleanup was hidden")
	}
	allow := apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret, DefaultBranchOnly: true}
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), allow)
	if _, err := execute(t.Context(), call, err); err == nil {
		t.Fatal("conditioned regrant bypassed pending store cleanup")
	}
	assertGrantState(t, p, q, true)
	f.backend.Fail = ""
	call, err = p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), allow)
	if _, err := execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	if f.backend.Resources[ordinary] != nil {
		t.Fatal("conditioned regrant retained an ordinary-account value")
	}
	if _, err := putSecret(t, p, q, []byte("new-conditioned-value")); err != nil {
		t.Fatal(err)
	}
	if f.backend.Resources[ordinary] != nil {
		t.Fatal("conditioned rotation recreated an ordinary-account value")
	}
}
