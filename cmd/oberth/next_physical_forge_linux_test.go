package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
)

// The source adapter, Submitter, and Git cache are the production composition.
// Only upstream transport is replaced by a disposable local bare repository.
func TestNextSingleReadPhysicalForgeBound(t *testing.T) {
	for _, lookup := range []string{"promotion", "rerun"} {
		for _, mode := range []string{"cold", "warm", "expired"} {
			t.Run(lookup+"/"+mode, func(t *testing.T) {
				t.Parallel()
				singleReadPhysicalForgeBound(t, lookup, mode)
			})
		}
	}
}

func singleReadPhysicalForgeBound(t *testing.T, lookup, mode string) {
	forge := gittest.New(t)
	forge.Write(t, ".oberth/promotion.yaml", []byte("uplinks_may_promote: true\n"))
	forge.CommitFile(t, "policy")
	forge.Git(t, forge.Work, "push", forge.Bare, "main", "main:refs/heads/topic")
	runSHA := strings.Repeat("a", 40)
	if lookup == "rerun" {
		runSHA = strings.TrimSpace(forge.Git(t, forge.Work, "rev-parse", "HEAD"))
	}
	cache, trace := physicalReadCache(t, forge, mode)

	ownerFixture, _, _ := repositoryKeyFixture(t)
	owner := ownerFixture.owner
	owner.cache = cache
	owner.settings.SourceTimeoutSeconds = 60
	owner.settings.DefaultBranch = "refs/heads/main"
	owner.c.config.Public.URL = "https://oberth.ci"
	wiring, err := app.New(owner.wiringDeps(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = wiring.Close(context.Background()) })
	owner.wiring = wiring

	state, db, id, _ := serverReadFixture(t)
	_, err = db.ExecContext(t.Context(), `INSERT INTO payloads(digest,value) VALUES('physical-export','{"default_branch":{"ref":"refs/heads/main"}}')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `UPDATE runs SET ref='refs/heads/topic', status='passed', origin='{"actor":"worker","trigger":"branch"}',
        summary=json_set(summary,'$.ref','refs/heads/topic','$.status','passed','$.object_sha',?,'$.commit_sha',?),
        admission=json_set(admission,'$.source_bindings',json('[{"descriptor":{"kind":"main"},"export":{"$payload":"physical-export"}}]')) WHERE id=?`, runSHA, runSHA, id)
	if err != nil {
		t.Fatal(err)
	}
	if lookup == "rerun" {
		_, err = db.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.resumed_from',?) WHERE id=?`, strings.Repeat("b", 32), id)
		if err != nil {
			t.Fatal(err)
		}
	}
	svc := newPhysicalReadService(t, state, db, owner)
	who := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	call, err := svc.PrepareRunGet(t.Context(), who, apicontract.RunGetArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	assertPhysicalReadOperations(t, trace, mode)
	want := "oberth promote " + runSHA
	if lookup == "rerun" {
		want = "oberth run rerun " + id
	}
	if mode == "cold" {
		want = "oberth log " + id
	}
	if nextStepText(got.Next) != want {
		t.Fatalf("advice=%q, want %q", got.Next, want)
	}
}

func newPhysicalReadService(b testing.TB, s *store.Store, db *sql.DB, owner *serverOwners) *service.Service {
	_, e := db.ExecContext(b.Context(), `INSERT INTO keys(fingerprint,identity,admin,scope,kind,park_on_push) VALUES('bench','worker',0,'["origin"]','agent',1)`)
	if e != nil {
		b.Fatal(e)
	}
	unused := serverBenchUnused{}
	authority := currentAuthority{owner: &serverOwners{c: &composition{store: s}}}
	c := service.Config{Runs: s, Timing: s, Catalog: s, Events: s, Publications: s, Promotions: s, HoldStore: s,
		Authority: authority, Starter: unused, Source: serviceSource{owner.wiring, owner.settings.DefaultBranch}, AdviceFile: serviceGit{owner}.PolicyFile, AdviceRef: owner.cache.ResolveRef, Exec: unused, Git: serviceGit{owner}, MovingGit: ports.MovingGitFuncs{},
		Holds: ports.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) { return []model.LiveHold{}, nil }},
		Logs: ports.LogsFuncs{UsageFunc: func(_ context.Context, r stateport.Run) (logcontract.Usage, error) {
			return logcontract.Usage{PhysicalRunID: r.ID}, nil
		}},
		Now: serverReadClock, AfterFunc: nil, NewID: func() string { return "bench" }, OnError: func(e error) { b.Fatal(e) },
		People: service.People{Issues: s, Enrollment: s, Grants: s, Admin: s, Backup: s, Publication: unused, Cluster: unused, Administration: unused, Issuer: unused, Schedules: unused, Random: strings.NewReader("bench"), CAPin: "bench", PublicURL: "https://oberth.ci", BackupOptions: stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}},
	}
	c.AfterFunc = func(time.Duration, func()) service.Timer { panic("unexpected timer") }
	svc, e := service.New(b.Context(), c)
	if e != nil {
		b.Fatal(e)
	}
	b.Cleanup(func() {
		if e := svc.Shutdown(context.Background()); e != nil {
			b.Error(e)
		}
	})
	return svc
}

func physicalReadCache(t *testing.T, forge *gittest.Fixture, mode string) (*gitcache.Cache, string) {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "commands")
	wrapper := filepath.Join(t.TempDir(), "git-counter")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	script := "#!/bin/sh\nop=\nexternal=0\nfor arg in \"$@\"; do\n case \"$arg\" in\n clone|fetch|ls-remote) op=\"$arg\";;\n esac\n if test \"$arg\" = " + quote(forge.Bare) + "; then external=1; fi\ndone\nif test \"$external\" = 1 && test -n \"$op\"; then printf '%s\\n' \"$op\" >> " + quote(trace) + "; fi\nexec " + quote(forge.Binary) + " \"$@\"\n"
	if err := testwait.WriteExecutable(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var offset atomic.Int64
	now := func() time.Time { return serverReadClock().Add(time.Duration(offset.Load())) }
	cache, err := gitcache.New(t.Context(), gitcache.Config{
		Root: filepath.Join(t.TempDir(), "cache"), Scratch: filepath.Join(t.TempDir(), "scratch"), Binary: wrapper, Now: now,
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{RepositoryID: 1, URL: forge.Bare, DefaultBranch: "refs/heads/main"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	const repo = "origin/team/repo"
	if mode != "cold" {
		if err := cache.Init(t.Context(), repo); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "expired" {
		offset.Add(int64(46 * time.Second))
	}
	if err := os.WriteFile(trace, nil, 0600); err != nil {
		t.Fatal(err)
	}

	return cache, trace
}

func assertPhysicalReadOperations(t *testing.T, trace, mode string) {
	t.Helper()
	commands, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	operations := strings.Fields(string(commands))
	t.Logf("mirror=%s forge_operations=%d commands=%v", mode, len(operations), operations)
	if len(operations) > 1 {
		t.Errorf("single run read exceeds one forge operation: %v", operations)
	}
	for _, op := range operations {
		if op == "clone" || op == "fetch" {
			t.Errorf("advice must never clone or fetch: %v", operations)
		}
	}
}
