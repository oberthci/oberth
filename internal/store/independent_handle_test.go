package store_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func independentClock() time.Time {
	return time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)
}

func independentOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func independentStorePair(t *testing.T) (*store.Store, *store.Store, string) {
	t.Helper()
	options := store.DefaultOptions(independentClock)
	path := filepath.Join(t.TempDir(), "state.sqlite")
	reader, err := store.Create(t.Context(), path, options)
	independentOK(t, err)
	t.Cleanup(func() { independentOK(t, reader.Close()) })
	writer, err := store.Open(t.Context(), path, options)
	independentOK(t, err)
	t.Cleanup(func() { independentOK(t, writer.Close()) })
	independentOK(t, writer.RegisterUpstream(t.Context(), stateport.Action{Actor: "operator"}, stateport.Upstream{Name: "origin", Org: "team", Kind: "git", BaseURL: "https://oberth.ci", KeyName: "source"}))
	return reader, writer, path
}

// This is the reviewer's real SQLite reproduction: warm A, commit through B,
// then compare A's completed read with B's independently read committed facts.
func TestIndependentHandleFreshness(t *testing.T) {
	reader, writer, _ := independentStorePair(t)
	t.Run("events", func(t *testing.T) { independentEventFreshness(t, reader, writer) })
	t.Run("catalogue", func(t *testing.T) { independentCatalogueFreshness(t, reader, writer) })
}

func independentEventFreshness(t *testing.T, reader, writer *store.Store) {
	t.Helper()
	filter := stateport.EventFilter{Limit: 200}
	before, err := reader.Events(t.Context(), filter)
	independentOK(t, err)
	independentOK(t, writer.RecordEvents(t.Context(), []stateport.EventWrite{{Dedupe: "external-event", Event: model.AgentEvent{Kind: "run.updated", Repo: "origin/team/repo", At: independentClock(), Summary: "updated"}}}))
	after, err := reader.Events(t.Context(), filter)
	independentOK(t, err)
	oracle, err := writer.Events(t.Context(), filter)
	independentOK(t, err)
	if len(oracle.Events) != 1 {
		t.Fatal("writer did not commit event", oracle)
	}
	if len(after.Events) != 1 || after.LatestID != oracle.LatestID {
		t.Fatalf("completed read stays stale after independent commit: before=%d after=%d committed=%d", before.LatestID, after.LatestID, oracle.LatestID)
	}
}

func independentCatalogueFreshness(t *testing.T, reader, writer *store.Store) {
	t.Helper()
	before, err := reader.RepositoryScope(t.Context(), []string{"origin"})
	independentOK(t, err)
	if len(before) != 0 {
		t.Fatal("unexpected initial catalogue", before)
	}
	repo, err := writer.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, "origin/team/repo")
	independentOK(t, err)
	after, err := reader.RepositoryScope(t.Context(), []string{"origin"})
	independentOK(t, err)
	oracle, err := writer.RepositoryScope(t.Context(), []string{"origin"})
	independentOK(t, err)
	if len(oracle) != 1 || oracle[0] != repo.Canonical {
		t.Fatal("writer did not commit repository", oracle)
	}
	if len(after) != 1 || after[0] != repo.Canonical {
		t.Fatalf("completed catalogue stays stale after independent commit: got=%v committed=%v", after, oracle)
	}
}

func TestIndependentHandleRetention(t *testing.T) {
	reader, writer, _ := independentStorePair(t)
	independentOK(t, writer.RecordEvents(t.Context(), []stateport.EventWrite{{Dedupe: "retained-event", Event: model.AgentEvent{Kind: "run.finished", Repo: "origin/team/repo", At: independentClock(), Summary: "finished"}}}))
	filter := stateport.EventFilter{Limit: 200, InitialHistory: true}
	before, err := reader.Events(t.Context(), filter)
	independentOK(t, err)
	if len(before.Events) != 1 || before.Gap {
		t.Fatal("retention fixture did not warm a continuous page", before)
	}
	until := independentClock().Add(time.Hour)
	independentOK(t, writer.RetainEvents(t.Context(), until, until))
	after, err := reader.Events(t.Context(), filter)
	independentOK(t, err)
	oracle, err := writer.Events(t.Context(), filter)
	independentOK(t, err)
	if len(oracle.Events) != 0 || !oracle.Gap {
		t.Fatal("writer did not retain the pruning watermark", oracle)
	}
	if len(after.Events) != 0 || !after.Gap || after.LatestID != oracle.LatestID || after.NextAfterID != oracle.NextAfterID {
		t.Fatal("completed page hid independent retention and its gap", after, oracle)
	}
}

func TestIndependentProcessFreshness(t *testing.T) {
	const marker = "OBERTH_TEST_INDEPENDENT_STORE"
	if path := os.Getenv(marker); path != "" {
		writer, err := store.Open(t.Context(), path, store.DefaultOptions(independentClock))
		independentOK(t, err)
		independentOK(t, writer.RecordEvents(t.Context(), []stateport.EventWrite{{Dedupe: "process-event", Event: model.AgentEvent{Kind: "run.updated", Repo: "origin/team/repo", Summary: "process commit"}}}))
		independentOK(t, writer.Close())
		return
	}
	reader, _, path := independentStorePair(t)
	filter := stateport.EventFilter{Limit: 200}
	before, err := reader.Events(t.Context(), filter)
	independentOK(t, err)
	if len(before.Events) != 0 {
		t.Fatal("process fixture already contains an event", before)
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestIndependentProcessFreshness$", "-test.timeout=30s")
	child.Env = append(os.Environ(), marker+"="+path)
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("independent writer process failed: %v\n%s", err, output)
	}
	after, err := reader.Events(t.Context(), filter)
	independentOK(t, err)
	if len(after.Events) != 1 || after.Events[0].Summary != "process commit" {
		t.Fatal("completed page missed another process's commit", after)
	}
}
