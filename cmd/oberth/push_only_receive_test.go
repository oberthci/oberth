package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestPushOnlyScopeReplacesStoredReceiveAuthority(t *testing.T) {
	for _, kind := range []string{"operator", "installer", "agent"} {
		for _, admin := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/admin=%t", kind, admin), func(t *testing.T) {
				checkPushOnlyScope(t, kind, admin)
			})
		}
	}
}

func pushOnlyReceiveFixture(t *testing.T, kind string, admin bool) (*service.Service, currentAuthority, *store.Store) {
	t.Helper()
	db, err := openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(serverReadClock))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	action := stateport.Action{Actor: "owner"}
	for _, key := range []stateport.Key{{Identity: "owner", Fingerprint: "owner", Kind: "operator", Admin: true}, {Identity: "lane", Fingerprint: "lane", Kind: kind, ParkOnPush: kind == "agent", Admin: admin}} {
		if err := db.RegisterKey(t.Context(), action, key); err != nil {
			t.Fatal(err)
		}
	}
	// A second active administrator permits narrowing an administrator key.
	if err := db.AddCredential(t.Context(), action, stateport.Credential{Fingerprint: "owner", Digest: strings.Repeat("a", 64), ExpiresAt: serverReadClock().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := db.RegisterUpstream(t.Context(), action, stateport.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}); err != nil {
		t.Fatal(err)
	}
	const repo = "origin/team/widget"
	if _, err := db.RegisterRepository(t.Context(), action, repo); err != nil {
		t.Fatal(err)
	}
	authority := currentAuthority{&serverOwners{c: &composition{store: db}}}
	unused := serverBenchUnused{}
	cfg := service.Config{Runs: db, Catalog: db, Events: db, Publications: db, Promotions: db, HoldStore: db,
		Authority: authority, Starter: unused, Source: serviceSource{defaultBranch: "refs/heads/main"}, Exec: unused, Git: ports.GitFuncs{}, MovingGit: ports.MovingGitFuncs{}, Holds: ports.HoldExecFuncs{}, Logs: ports.LogsFuncs{},
		Now: serverReadClock, NewID: func() string { return "scope" }, AfterFunc: func(time.Duration, func()) service.Timer { panic("unexpected timer") }, OnError: func(err error) { t.Error(err) },
		People: service.People{Issues: db, Enrollment: db, Grants: db, Admin: db, Backup: db, Publication: unused, Cluster: unused, Administration: unused, Issuer: unused, Schedules: unused, BackupOptions: stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}, Random: strings.NewReader("scope"), CAPin: "pin", PublicURL: "https://oberth.ci"},
	}
	svc, err := service.New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc, authority, db
}

func checkPushOnlyScope(t *testing.T, kind string, admin bool) {
	t.Helper()
	svc, authority, db := pushOnlyReceiveFixture(t, kind, admin)
	const repo = "origin/team/widget"

	stale, err := authority.byFingerprint(t.Context(), "lane", "ssh")
	if err != nil {
		t.Fatal(err)
	}
	update := service.RefUpdate{ID: "before", Repo: repo, Ref: "refs/heads/main", ObjectSHA: strings.Repeat("b", 40), CommitSHA: strings.Repeat("b", 40), Actor: stale, Run: true}
	_, err = svc.Decide(t.Context(), update)
	if kind == "agent" {
		if publicerr.Classify(err).Code() != publicerr.Forbidden {
			t.Fatal("ordinary agent default branch changed", err)
		}
	} else if err != nil {
		t.Fatal("ordinary operator default branch changed", err)
	}
	owner := actor.Actor{Identity: "owner", Fingerprint: "owner", AuthMethod: "bearer", Admin: true}
	scope := []*string{new(":push"), new(repo)}
	call, err := svc.PrepareUplinkScope(t.Context(), apicontract.Caller{Actor: owner}, apicontract.UplinkScopeArgs{Identity: "lane", Fingerprint: "lane", Scope: &scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkNarrowedReceive(t, svc, update)
	stored, err := db.Key(t.Context(), "lane")
	if err != nil || stored.Kind != kind || stored.ParkOnPush != (kind == "agent") || stored.Admin != admin {
		t.Fatal("scope change rewrote immutable key policy", err)
	}
	if _, err := svc.PreparePromote(t.Context(), apicontract.Caller{Actor: stale}, apicontract.PromoteArgs{}); publicerr.Classify(err).Code() != publicerr.Forbidden {
		t.Fatal("narrowed key retained promotion", err)
	}
}

func checkNarrowedReceive(t *testing.T, svc *service.Service, update service.RefUpdate) {
	t.Helper()
	const repo = "origin/team/widget"

	// Reuse the pre-change SSH actor: receive must reload current scope and policy.
	update.ID = "after"
	if _, err := svc.Decide(t.Context(), update); publicerr.Classify(err).Code() != publicerr.Forbidden {
		t.Fatal("narrowed key moved default branch", err)
	}
	for _, ref := range []string{"refs/tags/v1.2.3", "refs/tags/checkpoint"} {
		update.Ref = ref
		if _, err := svc.Decide(t.Context(), update); publicerr.Classify(err).Code() != publicerr.Forbidden {
			t.Fatal("narrowed key retained tag authority", err)
		}
	}
	update.Ref, update.ID, update.Run = "refs/heads/fix/2297-lane", "park", false
	d, err := svc.Decide(t.Context(), update)
	if err != nil || d.Action != "parked" || !slices.Equal(d.Request.Actor.Scope, []string{":push", repo}) {
		t.Fatal("narrowed key lost scoped agent receive policy", d.Action, err)
	}
	update.Run = true
	if d, err := svc.Decide(t.Context(), update); err != nil || d.Action != "run" {
		t.Fatal("narrowed key cannot run branch CI", d.Action, err)
	}
}
