package main

import (
	"io"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestArchiveRegistrationFailurePreservesDeliveryAndSQLUnknown(t *testing.T) {
	f := newDeliveryFixture(t)
	f.o.c.diagnostic = io.Discard
	f.o.c.logs.BindArchiveOwner(f.o.c.store)
	changed := f.o.c.store.Subscribe(stateport.ChangeScope{Runs: []string{f.run.ID}})
	defer changed.Close()
	archiveTestOK(t, os.Chmod(f.logDir, 0500))
	t.Cleanup(func() { _ = os.Chmod(f.logDir, 0700) })
	reply := deliveryRequest(t, f.handler(t), f.jwt, `{"path":"registry/value"}`)
	archiveTestOK(t, os.Chmod(f.logDir, 0700))
	if reply.Code != 200 {
		t.Fatal("receipt storage changed successful delivery", reply.Code)
	}
	select {
	case <-changed.C:
	default:
		t.Fatal("unknown retained evidence did not wake its run observer")
	}
	archiveTestOK(t, f.o.c.logs.Close())
	archiveTestOK(t, f.o.c.store.Close())
	db, err := store.Open(t.Context(), f.o.c.config.DatabaseFile, store.DefaultOptions(f.o.c.clock.Now))
	archiveTestOK(t, err)
	defer func() { _ = db.Close() }()
	logs, err := runlog.Open(t.Context(), f.logDir, 4096)
	archiveTestOK(t, err)
	defer func() { _ = logs.Close() }()
	logs.BindArchiveOwner(db)
	state, err := db.ArchiveState(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	if !state.CompletionUnknown || state.Handoff != nil {
		t.Fatal("restart forgot failed callback registration", state)
	}
	archiveTestOK(t, logs.Append(t.Context(), f.run.ID, []byte("later output")))
	r, err := db.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	if err := logs.CompleteArchive(t.Context(), r.ID, "workflow-uid", false); err == nil {
		t.Fatal("later write converted unknown registration into handoff")
	}
	if got, err := logs.Infrastructure(t.Context(), r.ID); err == nil {
		t.Fatal("restart exposed certain delivery history", got)
	}
}
