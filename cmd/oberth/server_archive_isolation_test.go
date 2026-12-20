package main

import (
	"context"
	"database/sql"
	"net/url"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

type waitingArchiveOwner struct {
	*store.Store
	started chan struct{}
}

func (o waitingArchiveOwner) CommitArchive(ctx context.Context, id string, p logcontract.ArchiveProof) error {
	close(o.started)
	return o.Store.CommitArchive(ctx, id, p)
}

func TestArchiveHandoffRealSQLWriterIsolation(t *testing.T) {
	f := newDeliveryFixture(t)
	other := archiveOtherRun(t, f)
	started := make(chan struct{})
	f.o.c.logs.BindArchiveOwner(waitingArchiveOwner{f.o.c.store, started})
	archiveTestOK(t, f.o.c.logs.Append(t.Context(), f.run.ID, []byte("old")))
	archiveTestOK(t, f.o.c.logs.Append(t.Context(), other, []byte("live")))
	r, err := f.o.c.store.Run(t.Context(), f.run.ID)
	archiveTestOK(t, err)
	archiveTestOK(t, f.o.c.store.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	dsn := (&url.URL{Scheme: "file", Path: f.o.c.config.DatabaseFile, RawQuery: "_txlock=immediate"}).String()
	db, err := sql.Open("sqlite", dsn)
	archiveTestOK(t, err)
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(t.Context(), nil)
	archiveTestOK(t, err)
	defer func() { _ = tx.Rollback() }()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- f.o.c.logs.CompleteArchive(ctx, r.ID, string(f.w.UID), false) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("handoff never reached SQL", ctx.Err())
	}
	write, stop := context.WithTimeout(t.Context(), 30 * time.Second)
	err = f.o.c.logs.Append(write, other, []byte(" progress"))
	stop()
	archiveTestOK(t, tx.Rollback())
	archiveTestOK(t, err)
	archiveTestOK(t, <-finished)
}

func archiveOtherRun(t *testing.T, f deliveryFixture) string {
	t.Helper()
	r := f.run
	request := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeInspect, Repository: r.Repo, RunID: "other-run", Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: *r.CommitSHA, FileBlob: r.ObjectSHA, Trigger: r.Origin.Trigger, SelectedFile: ".oberth/build.yaml", Document: []byte(starterWorkflow())}
	p, err := argoworkflow.Prepare(t.Context(), request, argoworkflow.Policy{}, admissioncontract.PrepareHooks{OfflineValidation: true})
	archiveTestOK(t, err)
	author := actor.Actor{Identity: "operator", AuthMethod: "cert"}
	ci := model.CIRequest{Actor: author, ReceiveID: "archive-other", Repo: r.Repo, Ref: r.Ref, ObjectSHA: r.ObjectSHA, CommitSHA: r.CommitSHA, Trigger: r.Origin.Trigger}
	_, err = f.o.c.store.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID, Repository: ci.Repo, Actor: author, Runs: []stateport.Acceptance{{Request: ci, Prepared: p}}})
	archiveTestOK(t, err)
	return request.RunID
}
