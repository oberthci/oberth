package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/store"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
)

// External effects are not exercised by these read benchmarks. Embedding the
// unused ports makes any accidental call fail, rather than silently doing I/O.
type serverBenchUnused struct {
	service.Starter
	service.Source
	service.Exec
	service.AuthorityPublication
	service.ClusterPolicy
	service.Administration
	service.Issuer
	service.Schedules
}

// Read fixtures supply the configured default and local branch catalogue.
func (serverBenchUnused) DefaultBranch(context.Context, string) (string, error) {
	return "refs/heads/main", nil
}

func (serverBenchUnused) RepositoryIdentity(context.Context, stateport.Repository, string) (apicontract.RepositoryIdentity, error) {
	return apicontract.RepositoryIdentity{Source: "fixture", Fingerprint: "fixture"}, nil
}

// BenchmarkServerRead includes preparation, live authorization before delivery,
// public projection and JSON encoding. Live hold/log adapters return no holds
// and local usage; no native cluster, HTTP transport or polling sleep is timed.
func BenchmarkServerRead(b *testing.B) {
	s, db, id, meter := serverReadFixture(b)
	svc := newServerBenchService(b, s, db)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	terminalID := "00000000000000000000000000001362" // 4962 passed.
	cases := []struct {
		name string
		read func() (any, error)
	}{
		{"run_list_3", func() (any, error) {
			c, e := svc.PrepareRunList(b.Context(), caller, apicontract.RunListArgs{Repo: []string{"origin/team/repo"}, Limit: 3})
			return serverBenchCall(b.Context(), c, e)
		}},
		{"run_get", func() (any, error) {
			c, e := svc.PrepareRunGet(b.Context(), caller, apicontract.RunGetArgs{ID: id})
			return serverBenchCall(b.Context(), c, e)
		}},
		{"run_wait_terminal", func() (any, error) {
			c, e := svc.PrepareRunWait(b.Context(), caller, apicontract.RunWaitArgs{ID: terminalID})
			return serverBenchCall(b.Context(), c, e)
		}},
		{"events_wait_snapshot", func() (any, error) {
			c, e := svc.PrepareEventsWait(b.Context(), caller, apicontract.EventsWaitArgs{Repos: []string{"origin/team/repo"}, Snapshot: true})
			return serverBenchCall(b.Context(), c, e)
		}},
		{"hold_list", func() (any, error) {
			c, e := svc.PrepareRunHoldList(b.Context(), caller, apicontract.RunHoldListArgs{ID: id})
			return serverBenchCall(b.Context(), c, e)
		}},
		{"hold_list_terminal", func() (any, error) {
			c, e := svc.PrepareRunHoldList(b.Context(), caller, apicontract.RunHoldListArgs{ID: terminalID})
			return serverBenchCall(b.Context(), c, e)
		}},
		{"issue_list", func() (any, error) {
			c, e := svc.PrepareIssueList(b.Context(), caller, apicontract.IssueListArgs{Limit: 20})
			return serverBenchCall(b.Context(), c, e)
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) { benchmarkServerJSON(b, meter, tc.read) })
	}
}

func benchmarkServerJSON(b *testing.B, meter *atomic.Int64, read func() (any, error)) {
	if _, e := read(); e != nil {
		b.Fatal(e)
	}
	start := meter.Load()
	b.ReportAllocs()
	for b.Loop() {
		v, e := read()
		if e != nil {
			b.Fatal(e)
		}
		if _, e = json.Marshal(v); e != nil {
			b.Fatal(e)
		}
	}
	b.ReportMetric(float64(meter.Load()-start)/float64(b.N), "SQL/op")
}

func serverBenchCall[T any](ctx context.Context, call apicontract.Call[T], err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return call(ctx)
}

func newServerBenchService(b testing.TB, s *store.Store, db *sql.DB, holdLists ...func(context.Context, stateport.Run) ([]model.LiveHold, error)) *service.Service {
	_, e := db.ExecContext(b.Context(), `INSERT INTO keys(fingerprint,identity,admin,scope,kind,park_on_push) VALUES('bench','worker',0,'["origin"]','agent',1)`)
	if e != nil {
		b.Fatal(e)
	}
	unused := serverBenchUnused{}
	authority := currentAuthority{owner: &serverOwners{c: &composition{store: s}}}
	c := service.Config{Runs: s, Timing: s, Catalog: s, Events: s, Publications: s, Promotions: s, HoldStore: s,
		Authority: authority, Starter: unused, Source: unused, Exec: unused, Git: ports.GitFuncs{ListRefsFunc: func(context.Context, string) ([]gitport.Ref, error) {
			return []gitport.Ref{{Name: "refs/heads/main"}}, nil
		}}, MovingGit: ports.MovingGitFuncs{},
		Holds: ports.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) { return []model.LiveHold{}, nil }},
		Logs: ports.LogsFuncs{UsageFunc: func(_ context.Context, r stateport.Run) (logcontract.Usage, error) {
			return logcontract.Usage{PhysicalRunID: r.ID}, nil
		}},
		Now: serverReadClock, AfterFunc: nil, NewID: func() string { return "bench" }, OnError: func(e error) { b.Fatal(e) },
		People: service.People{Issues: s, Enrollment: s, Grants: s, Admin: s, Backup: s, Publication: unused, Cluster: unused, Administration: unused, Issuer: unused, Schedules: unused, Random: strings.NewReader("bench"), CAPin: "bench", PublicURL: "https://oberth.ci", BackupOptions: stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}},
	}
	if len(holdLists) != 0 {
		c.Holds = ports.HoldExecFuncs{ListFunc: holdLists[0]}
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
