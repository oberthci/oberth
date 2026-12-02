package main

import (
	"context"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func liveLogAvailable(selector runlog.Selector, meta runlog.Meta, err error) bool {
	return meta.Follow && selector.NodeID != "" && selector.Container != "" && err != nil && publicerr.Classify(err).Code() == publicerr.InvalidTransition
}

func (l serverLogs) readLiveLog(ctx context.Context, r stateport.Run, q runlog.ReadRequest) ([]byte, runlog.Meta, error) {
	entries, err := l.owner.c.logs.Containers(ctx, r.ID)
	if err != nil {
		return nil, runlog.Meta{}, err
	}
	for _, entry := range entries {
		if entry.State != runlog.Following || entry.NodeID != q.Selector.NodeID || entry.Container != q.Selector.Container {
			continue
		}
		binding, found, err := l.owner.native.Find(ctx, r)
		if err != nil {
			return nil, runlog.Meta{}, err
		}
		if !found {
			break
		}
		source, err := l.owner.native.OpenLog(ctx, binding, entry, false)
		if err != nil {
			return nil, runlog.Meta{}, err
		}
		defer func() { _ = source.Close() }()
		return runlog.ReadLive(ctx, source, q.Filter)
	}
	return nil, runlog.Meta{}, publicerr.New(publicerr.Unavailable, "Live log is unavailable.", "Read the run status and retry the log.", nil)
}
