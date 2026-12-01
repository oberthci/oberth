package service_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/secretstore"
	"github.com/oberthci/oberth/internal/service"
)

func TestRVL17ApprovalRejectsNarrowedRepositoryScope(t *testing.T) {
	p := people(t)
	f := attachRevokeStore(t, p)
	q := secretTarget()
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret})
	if err != nil {
		t.Fatal(err)
	}
	a := admin()
	a.Scope = []string{"other"}
	p.f.store.Actors[a.Fingerprint] = a
	grant, err := call(t.Context())
	if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden || len(f.backend.Calls) != 0 || len(p.publish.Repositories) != 0 {
		t.Fatalf("narrowed administrator retained repository authority: grant=%+v err=%v storeCalls=%d published=%v", grant, err, len(f.backend.Calls), p.publish.Repositories)
	}
}

func TestPresenceRoutingFailureKeepsApprovalAndRefusesList(t *testing.T) {
	p := people(t)
	f := attachRevokeStore(t, p)
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: reviewAddressTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "LIST" {
			return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{"errors":["private-store-response: no handler for route"]}`))}, nil
		}
		return f.RoundTrip(r)
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	writer := f.writer
	writer.Client = client
	p.f.c.People.SecretWriter = writer
	p.f.restart(t)
	q := secretTarget()
	call, err := p.f.s.PrepareAccessAllow(t.Context(), adminCaller(), apicontract.AccessAllowArgs{Repo: q.Repo, Workflow: q.Workflow, Step: q.Step, Secret: q.Secret})
	grant, err := execute(t.Context(), call, err)
	if err != nil || grant.Status != "approved" || len(grant.Presence) != 0 || !strings.Contains(grant.Warning, "Secret presence check failed.") || strings.Contains(grant.Warning, "private-store-response") || strings.Contains(grant.Warning, "absent") {
		t.Fatal("routing failure changed saved approval or invented absence", grant, err)
	}
	list, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: q.Repo})
	page, err := execute(t.Context(), list, err)
	requireCode(t, err, publicerr.Unavailable)
	if len(page.Grants) != 0 || strings.Contains(err.Error(), "private-store-response") {
		t.Fatal("routing failure leaked a partial page or private response", page, err)
	}
}

type rvFailingPresence struct {
	service.SecretWriter
	calls  int
	failAt int
}

func (w *rvFailingPresence) Present(ctx context.Context, account, path string) (bool, error) {
	w.calls++
	if w.calls == w.failAt {
		return false, errors.New("synthetic presence failure")
	}
	return w.SecretWriter.Present(ctx, account, path)
}

func TestRVL17PresenceDiscardsEarlierGrantOnLaterFailure(t *testing.T) {
	p := people(t)
	attachRevokeStore(t, p)
	q := secretTarget()
	approveSecret(t, p, q)
	q.Secret = "registry/second"
	approveSecret(t, p, q)
	failing := &rvFailingPresence{SecretWriter: p.f.c.People.SecretWriter, failAt: 3}
	p.f.c.People.SecretWriter = failing
	p.f.restart(t)
	call, err := p.f.s.PrepareAccessList(t.Context(), adminCaller(), apicontract.AccessListArgs{Repo: q.Repo})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err == nil || publicerr.Classify(err).Code() != publicerr.Unavailable || len(page.Grants) != 0 || failing.calls != 3 {
		t.Fatalf("late failure returned a partial page: page=%+v err=%v checks=%d", page, err, failing.calls)
	}
}
