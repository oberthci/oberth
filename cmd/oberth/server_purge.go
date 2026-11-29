package main

import (
	"context"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

const (
	archiveCompletionUnknownReason = "archive completion unknown"
	archiveCompletionUnknownRemedy = "Keep these logs until native collection and durable receipt transfer are proved."
	archiveRemovalPendingReason    = "logs awaiting purge reconciliation"
	archiveRemovalPendingRemedy    = "Keep the retained logs until the removal and crash-recovery protocol is available."
)

// The P1 phase can transfer ownership, but cannot yet authorize file removal.
// P2 must reconcile directory durability and ambiguous deletion before enabling it.
func (l serverLogs) PreparePurge(ctx context.Context, r stateport.Run, action stateport.Action) error {
	if err := l.owner.c.logs.ReconcileArchive(ctx, r.ID); err != nil {
		return err
	}
	state, err := l.owner.c.store.ArchiveState(ctx, r.ID)
	if err != nil {
		return err
	}
	if state.Receipt != "" && state.Snapshot != nil {
		return archiveRemovalPending()
	}
	if state.Handoff == nil {
		return publicerr.New(publicerr.Conflict, archiveCompletionUnknownReason, archiveCompletionUnknownRemedy, nil)
	}
	p, err := l.owner.c.logs.PrepareArchive(ctx, r.ID)
	if err != nil {
		return err
	}
	err = archiveTransferHeadroom(l.owner.c.config.DatabaseFile)
	if err == nil {
		err = l.owner.c.store.BeginArchivePurge(ctx, action, store.ArchiveTransfer{RunID: r.ID, Receipt: "logs:" + r.ID, Snapshot: p.Snapshot})
	}
	resolve, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	confirmed, lookup := p.Resolve(resolve)
	if lookup != nil {
		return errors.Join(err, lookup)
	}
	if !confirmed {
		return errors.Join(err, publicerr.New(publicerr.Conflict, archiveCompletionUnknownReason, archiveCompletionUnknownRemedy, nil))
	}
	return archiveRemovalPending()
}

func archiveRemovalPending() error {
	return publicerr.New(publicerr.Conflict, archiveRemovalPendingReason, archiveRemovalPendingRemedy, nil)
}
