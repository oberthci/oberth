package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Measure native one-shot preparation and the cache against identical SQL owners.
// Raw event/catalogue reads isolate SQL reuse from generation-result sharing.
// read-prepares/op counts SQL query preparations, excluding the driver's internal
// transaction-control statements and SQLite's automatic schema recompilations.
func BenchmarkReaderStatements(b *testing.B) {
	for _, cached := range []bool{false, true} {
		mode := "before"
		if cached {
			mode = "after"
		}
		b.Run(mode, func(b *testing.B) {
			for _, name := range []string{"events_wait", "run_get", "run_list", "catalogue"} {
				b.Run(name, func(b *testing.B) {
					benchmarkReaderStatements(b, name, cached)
				})
			}
		})
	}
}

func benchmarkReaderStatements(b *testing.B, name string, cached bool) {
	s := benchmarkStore(b)
	id := seedRunView(b, s, 4)
	err := s.RecordEvents(b.Context(), []stateport.EventWrite{{Dedupe: "bench", Event: model.AgentEvent{
		Kind: "run.updated", Repo: "origin/team/repo", RunID: id, At: s.options.Clock(),
	}}})
	if err != nil {
		b.Fatal(err)
	}
	db, meter := meteredReaders(s, cached)
	if err := s.readers.Close(); err != nil {
		b.Fatal(err)
	}
	s.readers = db
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	read := benchmarkReaderCall(b, s, id, name)
	if err := read(); err != nil {
		b.Fatal(err)
	}
	start := meter.prepares.Load()
	b.ReportAllocs()
	for b.Loop() {
		if err := read(); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(meter.prepares.Load()-start)/float64(b.N), "read-prepares/op")
}

func benchmarkReaderCall(b *testing.B, s *Store, id, name string) func() error {
	switch name {
	case "events_wait":
		return func() error {
			_, err := s.readEvents(b.Context(), stateport.EventFilter{Repositories: []string{"origin/team/repo"}, Limit: 20})
			return err
		}
	case "run_get":
		return func() error { _, err := s.Run(b.Context(), id); return err }
	case "run_list":
		return func() error { _, err := s.Runs(b.Context(), stateport.RunFilter{Limit: 20}); return err }
	default:
		return func() error { _, err := s.repositoryScope(b.Context(), []string{"origin"}); return err }
	}
}
