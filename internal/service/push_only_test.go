package service_test

import (
	"encoding/base64"
	"github.com/oberthci/oberth/internal/actor"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestPushOnlyIdentityRefusesEveryOtherAction(t *testing.T) {
	allowed := map[string]bool{"push": true, "events_wait": true, "repo_list": true, "run_get": true, "run_list": true, "run_logs": true, "run_wait": true, "commit_status": true, "commit_wait": true, "issue_get": true, "issue_append": true, "run_hold_list": true, "run_hold_claim": true, "run_hold_exec": true, "run_resume": true, "run_patch": true, "run_cancel": true, "run_hold_abandon": true, "client_renew": true}
	for _, admin := range []bool{false, true} {
		f := setup(t)
		a := caller()
		a.Admin, a.Scope = admin, []string{":push", repository}
		f.store.Actors[a.Fingerprint] = a
		for _, d := range apicontract.Definitions(f.s.Bindings()) {
			need, ok := apicontract.Required(d.Name)
			if !ok || need.Allows(a) != allowed[d.Name] {
				t.Errorf("push-only authority differs: %s admin=%v", d.Name, admin)
			}
			if allowed[d.Name] {
				continue
			}
			_, err := d.Prepare(t.Context(), apicontract.Caller{Actor: a}, d.NewInput())
			if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden {
				t.Errorf("push-only action reached inputs/dependencies: %s: %v", d.Name, err)
			}
		}
		for _, name := range []string{"push", "push_tag", "backup", "metrics"} {
			need, ok := apicontract.Required(name)
			if !ok || need.Allows(a) != allowed[name] {
				t.Errorf("push-only action authority differs: %s", name)
			}
		}
	}
}

func TestPushOnlyEnrollmentAndRepositoryBoundary(t *testing.T) {
	p := people(t)
	if _, err := p.state.RegisterRepository(t.Context(), stateport.Action{Actor: "owner"}, neighboringRepository); err != nil {
		t.Fatal(err)
	}
	p.f.c.Catalog, p.f.c.Runs, p.f.c.Events = p.state, p.state, p.state
	p.f.restart(t)
	actors := pushOnlyActors(t, p)
	seedRepositoryScopeRun(t, p, repository, runID)
	hidden := "abcdef02000000000000000000000002"
	seedRepositoryScopeRun(t, p, neighboringRepository, hidden)
	for _, who := range actors {
		if who.Admin || !slices.Equal(who.Scope, []string{":push", repository}) || !who.CanTouchRepository(repository) || who.CanTouchRepository(neighboringRepository) {
			t.Fatal("push-only authentication widened authority", who.AuthMethod)
		}
		p.f.store.Actors[who.Fingerprint] = who
		p.f.store.Policies[who.Fingerprint] = service.KeyPolicy{Agent: true}
		event := update()
		event.Actor, event.Ref = who, "refs/heads/fix/2297-push"
		decision, err := p.f.s.Decide(t.Context(), event)
		if err != nil || decision.Action != "run" {
			t.Fatal("push-only CI refused", decision.Action, err)
		}
		event.Repo = neighboringRepository
		_, err = p.f.s.Decide(t.Context(), event)
		requireCode(t, err, publicerr.NotFound)
		event.Repo, event.Ref = repository, "refs/heads/main"
		_, err = p.f.s.Decide(t.Context(), event)
		requireCode(t, err, publicerr.Forbidden)
		assertPushOnlyTransport(t, p, who, hidden)
	}
}

func pushOnlyActors(t *testing.T, p *peopleFixture) []actor.Actor {
	t.Helper()
	csr, key := publicKeys(t)
	digest := apicontract.SecretDigest("push-only-test")
	call, err := p.f.s.PrepareUplinkAdd(t.Context(), adminCaller(), apicontract.UplinkAddArgs{Identity: "lane-host", Scope: []string{":push", repository}, SshPublicKey: key, CSR: csr, BearerDigest: digest})
	result, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("push-only enrollment refused", err)
	}
	bearer, err := p.state.Authenticate(t.Context(), 0, digest)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := clientcert.ParseCertificate([]byte(result.Certificate))
	if err != nil {
		t.Fatal(err)
	}
	cert, err := p.state.AuthenticateCertificate(t.Context(), 0, base64.StdEncoding.EncodeToString(leaf.RawSubjectPublicKeyInfo))
	if err != nil {
		t.Fatal(err)
	}
	sshKey, err := p.state.SSHKey(t.Context(), result.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	ssh := actor.Actor{Identity: sshKey.Identity, Fingerprint: sshKey.Fingerprint, AuthMethod: "ssh", Scope: sshKey.Scope, Admin: sshKey.Admin}
	return []actor.Actor{bearer, cert, ssh}
}

func assertPushOnlyTransport(t *testing.T, p *peopleFixture, who actor.Actor, hidden string) {
	t.Helper()
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(apicontract.Caller{Actor: who, CredentialID: "push-test"}))
	for _, path := range []string{"/api/runs", "/api/repos", "/api/runs/" + runID} {
		w := scopedHTTPRequest(server, "GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), repository) || strings.Contains(w.Body.String(), neighboringRepository) {
			t.Fatal("push-only read scope", path, w.Code, w.Body.String())
		}
	}
	if w := scopedHTTPRequest(server, "GET", "/api/runs/"+hidden, ""); w.Code != 404 {
		t.Fatal("push-only hidden run exposed", w.Code)
	}
	for _, path := range []string{"/api/issues", "/api/status", "/api/uplinks", "/api/grants", "/metrics"} {
		if w := scopedHTTPRequest(server, "GET", path, ""); w.Code != 403 {
			t.Fatal("push-only unrelated read accepted", path, w.Code)
		}
	}
	if body := scopeMCPBody(t, scopedMCPRequest(server, "run_get", `{"id":"`+runID+`"}`)); strings.Contains(body, `"code":`) || !strings.Contains(body, runID) {
		t.Fatal("push-only MCP read refused", body)
	}
	for _, tool := range []string{"issue_update", "promote", "access_allow", "uplink_add"} {
		if body := scopeMCPBody(t, scopedMCPRequest(server, tool, `{}`)); !strings.Contains(body, `"code":"forbidden"`) {
			t.Fatal("push-only MCP action accepted", tool, body)
		}
	}
}

func TestPushOnlyInvitationAndScopeUpdates(t *testing.T) {
	p := people(t)
	p.f.c.Catalog = p.state
	p.f.restart(t)
	secret := strings.Repeat("s", 48)
	scope := []string{":push", repository}
	invite, err := p.f.s.PrepareUplinkInvite(t.Context(), adminCaller(), apicontract.UplinkInviteArgs{Identity: "invited-host", Scope: scope, ServerURL: "https://ci.example/mcp", SecretDigest: digestText(secret)})
	invitation, err := execute(t.Context(), invite, err)
	if err != nil {
		t.Fatal(err)
	}
	csr, key := publicKeys(t)
	redeemed, err := p.f.s.Redeem(t.Context(), invitation.ID, model.InviteRedemption{Secret: secret, ServerURL: invitation.ServerURL, CAPin: invitation.CAPin, CSR: csr, SSHPublicKey: key})
	if err != nil || !slices.Equal(redeemed.Scope, scope) {
		t.Fatal("invitation lost restriction", err)
	}
	stored, err := p.state.SSHKey(t.Context(), redeemed.SSHFingerprint)
	if err != nil || stored.Admin || !slices.Equal(stored.Scope, scope) {
		t.Fatal("redeemed key lost restriction", err)
	}
	existing := registerReviewKey(t, p, "existing-host")
	names := []*string{new(":push"), new(repository)}
	change, err := p.f.s.PrepareUplinkScope(t.Context(), adminCaller(), apicontract.UplinkScopeArgs{Identity: existing.Identity, Fingerprint: existing.Fingerprint, Scope: &names})
	if _, err = execute(t.Context(), change, err); err != nil {
		t.Fatal(err)
	}
	stored, err = p.state.Key(t.Context(), existing.Fingerprint)
	if err != nil || !slices.Equal(stored.Scope, scope) {
		t.Fatal("scope update lost restriction", err)
	}
}
