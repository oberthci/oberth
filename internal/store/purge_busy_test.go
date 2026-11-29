package store

import (
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPurgeBusyLoserPreservesWinnerRemoval(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	f.transfer(t)
	winner, err := f.logs.Purge(t.Context(), "run")
	requireOK(t, err)
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", winner))

	// Hold a real preparation's seal at its SQL lookup, after the winner saved
	// directory durability but before its finish. A second removal must refuse.
	started, release := make(chan struct{}), make(chan struct{})
	var lookups atomic.Int32
	f.logs.BindArchiveOwner(isolationArchiveOwner{f.db, func(ctx context.Context, _ string) error {
		if lookups.Add(1) == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := f.logs.PrepareArchive(ctx, "run"); done <- err }()
	defer func() { close(release); <-done }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("preparation did not hold the removal seal", ctx.Err())
	}
	loser, err := f.logs.Purge(ctx, "run")
	if err == nil || publicerr.Classify(err).Reason() != "archive ownership is sealed" || loser != (logcontract.ArchiveRemoval{}) {
		t.Fatal("busy loser performed removal work", loser, err)
	}
	requireOK(t, f.db.RecordArchiveRemoval(ctx, "run", "receipt", loser))
	state, err := f.db.ArchiveState(ctx, "run")
	requireOK(t, err)
	if !reflect.DeepEqual(state.Removal, &winner) {
		t.Fatal("busy loser overwrote winner removal", state.Removal, winner)
	}
	if err := f.db.FinishPurge(ctx, stateport.Action{Actor: "operator"}, "run", "receipt"); err != nil {
		t.Fatal("busy loser prevented winner finish", err)
	}
}

func TestPurgeNoWorkPreservesRemainingFacts(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	f.transfer(t)
	progress := logcontract.ArchiveRemoval{RemainingKnown: true, BodyRemaining: true, IndexRemaining: true, Reason: "log purge stopped"}
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", progress))
	var before, after string
	requireOK(t, f.db.readers.QueryRowContext(t.Context(), `SELECT snapshot FROM purge WHERE run_id='run'`).Scan(&before))
	requireOK(t, f.db.RecordArchiveRemoval(t.Context(), "run", "receipt", logcontract.ArchiveRemoval{}))
	requireOK(t, f.db.readers.QueryRowContext(t.Context(), `SELECT snapshot FROM purge WHERE run_id='run'`).Scan(&after))
	if before != after {
		t.Fatal("no-work refusal erased remaining-file facts")
	}
}
