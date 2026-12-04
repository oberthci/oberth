package main

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func liveLogAvailable(q runlog.ReadRequest, raw bool, meta runlog.Meta, err error) bool {
	selector := q.Selector
	return !raw && q.Filter.ByteOffset == nil && meta.Follow && selector.NodeID != "" && selector.Container != "" && err != nil && publicerr.Classify(err).Code() == publicerr.InvalidTransition
}

func (l serverLogs) readLiveLog(ctx context.Context, r stateport.Run, q runlog.ReadRequest) ([]byte, runlog.Meta, error) {
	release, err := apicontract.ReserveNativeLog(ctx)
	if err != nil {
		return nil, runlog.Meta{}, err
	}
	defer release()
	entries, err := l.owner.c.logs.Containers(ctx, r.ID)
	if err != nil {
		return nil, runlog.Meta{}, err
	}
	for _, entry := range entries {
		if !liveLogEntry(entry, q.Selector) {
			continue
		}
		binding, found, err := l.owner.native.Find(ctx, r)
		if err != nil {
			return nil, runlog.Meta{}, err
		}
		if !found {
			break
		}
		holds, err := l.owner.native.Holds(ctx, binding)
		if err != nil {
			return nil, runlog.Meta{}, err
		}
		if !slices.ContainsFunc(holds, func(h model.LiveHold) bool {
			return heldLogEntry(r.ID, entry, h)
		}) {
			break
		}
		source, err := l.owner.native.OpenLogPreview(ctx, binding, entry)
		if err != nil {
			return nil, runlog.Meta{}, err
		}
		defer func() { _ = source.Close() }()
		return runlog.ReadLive(ctx, source, q.Filter)
	}
	return nil, runlog.Meta{}, publicerr.New(publicerr.Unavailable, "Live log is unavailable.", "Read the run status and retry the log.", nil)
}

func liveLogEntry(entry runlog.ContainerLog, selector runlog.Selector) bool {
	return entry.State == runlog.Following && entry.Main && entry.NodeID == selector.NodeID && entry.Container == selector.Container
}

func heldLogEntry(run string, entry runlog.ContainerLog, h model.LiveHold) bool {
	return h.RunID == run && h.Step == entry.Step && h.NodeID == entry.NodeID && h.PodUID == entry.PodUID && h.PodName == entry.PodName && h.State == "held" && !h.AvailabilityUnknown && h.Generation > 0
}
