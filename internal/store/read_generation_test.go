package store

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestReadGenerationConnectionReplacement(t *testing.T) {
	reader := testStore(t)
	writer, err := Open(t.Context(), reader.path, reader.options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, writer.Close()) })
	filter := stateport.EventFilter{Limit: 200}
	before, err := reader.Events(t.Context(), filter)
	requireOK(t, err)
	if len(before.Events) != 0 {
		t.Fatal("replacement fixture already contains an event", before)
	}
	original := reader.readVersion.connection
	reader.idle.SetMaxIdleConns(0)
	reader.idle.SetMaxIdleConns(1)
	requireOK(t, writer.RecordEvents(t.Context(), []stateport.EventWrite{atomicEvent(writer, "replacement")}))
	conn, err := reader.idle.Conn(t.Context())
	requireOK(t, err)
	var version int64
	requireOK(t, conn.QueryRowContext(t.Context(), `PRAGMA data_version`).Scan(&version))
	// Version numbers can restart on a new connection. Force equal observed
	// numbers to exercise that condition independently of SQLite's initial value.
	reader.readVersion.value = version
	requireOK(t, conn.Close())
	after, err := reader.Events(t.Context(), filter)
	requireOK(t, err)
	if reader.readVersion.connection == original || len(after.Events) != 1 {
		t.Fatal("replacement connection reused an older completed snapshot", after)
	}
}

func TestReadGenerationProbeHonorsBudgetAndFailure(t *testing.T) {
	s := testStore(t)
	filter := stateport.EventFilter{Limit: 200}
	_, err := s.Events(t.Context(), filter)
	requireOK(t, err)
	held, err := s.idle.Conn(t.Context())
	requireOK(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Events(ctx, filter); !errors.Is(err, context.Canceled) {
		t.Fatal("cached page ignored the version-check budget", err)
	}
	requireOK(t, held.Close())
	requireOK(t, s.idle.Close())
	if _, err := s.Events(t.Context(), filter); err == nil {
		t.Fatal("failed version check served cached event facts")
	}
	if _, err := s.RepositoryScope(t.Context(), []string{"origin"}); err == nil {
		t.Fatal("failed version check served cached catalogue facts")
	}
}
