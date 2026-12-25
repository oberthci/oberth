package main

import (
	"context"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (l serverLogs) Usage(ctx context.Context, r stateport.Run) (logcontract.Usage, error) {
	usage, err := l.owner.c.logs.Usage(ctx, r.ID, l.owner.c.clock.Now())
	if err != nil {
		return usage, err
	}
	usage.ProtectionReason, err = l.owner.c.store.LogProtection(ctx, r.ID)
	if err != nil {
		return usage, err
	}
	receipt, err := l.owner.c.store.PurgeReceipt(ctx, r.ID)
	if missingStore(err) {
		return usage, nil
	}
	if err != nil {
		return usage, err
	}
	usage.PurgePending, usage.PurgeCompleted = !receipt.Completed, receipt.Completed
	if !receipt.CompletedAt.IsZero() {
		usage.PurgeTime = &receipt.CompletedAt
	}
	return usage, nil
}

func (a serverAdministration) logStoragePreview(ctx context.Context) (logcontract.StoragePreview, error) {
	started := a.owner.c.clock.Now()
	protected, err := a.owner.c.store.LogProtectionSnapshot(ctx)
	if err != nil {
		return logcontract.StoragePreview{}, err
	}
	preview, err := a.owner.c.logs.InventoryProtection(ctx, a.owner.c.clock.Now, func(_ context.Context, id string) (bool, error) {
		return protected[id], nil
	})
	if err != nil {
		return preview, err
	}
	preview.StartedAt = started
	state, err := stateStorageUsage(ctx, a.owner.c.config.DatabaseFile, a.owner.platform.executable)
	if err != nil {
		return preview, err
	}
	preview.State = &state
	preview.FinishedAt = a.owner.c.clock.Now()
	return preview, nil
}
