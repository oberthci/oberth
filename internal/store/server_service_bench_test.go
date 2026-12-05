package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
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

// BenchmarkServerRead includes preparation, live authorization before delivery,
// public projection and JSON encoding. Live hold/log adapters return no holds
// and local usage; no native cluster, HTTP transport or polling sleep is timed.
func BenchmarkServerRead(b *testing.B) {
	s := benchmarkStore(b)
	id := seedServerReads(b, s)
	meter := meterServerReaders(b, s)
	svc := newServerBenchService(b, s)
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "bench", Scope: []string{"origin"}}}
	terminalID := "00000000000000000000000000001362" // 4962 passed.
	cases := []struct {
		name string
		read func() (any, error)
	}{
		{"run_list_3", func() (any, error) {
			c, e := svc.PrepareRunList(b.Context(), caller, apicontract.RunListArgs{Repo: "origin/team/repo", Limit: 3})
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
		{"issue_list", func() (any, error) {
			c, e := svc.PrepareIssueList(b.Context(), caller, apicontract.IssueListArgs{Limit: 20})
			return serverBenchCall(b.Context(), c, e)
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) { benchmarkServerJSON(b, meter, tc.read) })
	}
}

func benchmarkServerJSON(b *testing.B, meter *statementMeter, read func() (any, error)) {
	if _, e := read(); e != nil {
		b.Fatal(e)
	}
	start := meter.queries.Load() + meter.controls.Load()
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
	b.ReportMetric(float64(meter.queries.Load()+meter.controls.Load()-start)/float64(b.N), "SQL/op")
}

func serverBenchCall[T any](ctx context.Context, call apicontract.Call[T], err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return call(ctx)
}

func newServerBenchService(b testing.TB, s *Store) *service.Service {
	_, e := s.writer.ExecContext(b.Context(), `INSERT INTO keys(fingerprint,identity,admin,scope,kind,park_on_push) VALUES('bench','worker',0,'["origin"]','agent',1)`)
	if e != nil {
		b.Fatal(e)
	}
	unused := serverBenchUnused{}
	authority := ports.AuthorityFuncs{CurrentFunc: func(ctx context.Context, a actor.Actor) (actor.Actor, error) {
		k, e := s.Key(ctx, a.Fingerprint)
		if e != nil {
			return actor.Actor{}, e
		}
		if k.Revoked || !k.ExpiresAt.IsZero() && !s.options.Clock().Before(k.ExpiresAt) {
			return actor.Actor{}, publicerr.New(publicerr.Forbidden, "credential revoked", "Use a current credential.", nil)
		}
		a.Identity, a.Admin, a.Scope = k.Identity, k.Admin, k.Scope
		return a, e
	}}
	c := service.Config{Runs: s, Timing: s, Catalog: s, Events: s, Publications: s, Promotions: s, HoldStore: s,
		Authority: authority, Starter: unused, Source: unused, Exec: unused, Git: ports.GitFuncs{}, MovingGit: ports.MovingGitFuncs{},
		Holds: ports.HoldExecFuncs{ListFunc: func(context.Context, stateport.Run) ([]model.LiveHold, error) { return []model.LiveHold{}, nil }},
		Logs: ports.LogsFuncs{UsageFunc: func(_ context.Context, r stateport.Run) (logcontract.Usage, error) {
			return logcontract.Usage{PhysicalRunID: r.ID}, nil
		}},
		Now: s.options.Clock, AfterFunc: nil, NewID: func() string { return "bench" }, OnError: func(e error) { b.Fatal(e) },
		People: service.People{Issues: s, Enrollment: s, Grants: s, Admin: s, Backup: s, Publication: unused, Cluster: unused, Administration: unused, Issuer: unused, Schedules: unused, Random: strings.NewReader("bench"), CAPin: "bench", PublicURL: "https://oberth.ci", BackupOptions: stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: Schema}},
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

// Instrument every reader pool, including data_version validation, with one
// counter and the normal connection-local prepared-statement cache.
func meterServerReaders(b testing.TB, s *Store) *statementMeter {
	b.Helper()
	meter := new(statementMeter)
	for _, pool := range []**sql.DB{&s.readers, &s.authReaders, &s.auditReaders, &s.idle} {
		old := *pool
		*pool = sql.OpenDB(readerConnector{driver: meteredReaderDriver{Driver: old.Driver(), meter: meter}, dsn: "file:" + s.path + "?mode=ro&_pragma=query_only(1)"})
		(*pool).SetMaxOpenConns(1)
		(*pool).SetMaxIdleConns(1)
		if e := old.Close(); e != nil {
			b.Fatal(e)
		}
	}
	if e := s.timing.page.Close(); e != nil {
		b.Fatal(e)
	}
	var e error
	s.timing.page, e = s.readers.PrepareContext(b.Context(), timingPageQuery)
	if e != nil {
		b.Fatal(e)
	}
	return meter
}
