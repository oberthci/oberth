package main

import (
	"context"
	"errors"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func liveLogAvailable(q runlog.ReadRequest, preview bool, meta runlog.Meta, err error) bool {
	selector := q.Selector
	return preview && q.Filter.ByteOffset == nil && meta.Follow && selector.NodeID != "" && selector.Container != "" && err != nil && publicerr.Classify(err).Code() == publicerr.InvalidTransition
}

// Only armed sources use native previews. Ordinary running steps retain the
// pending metadata that lets CLI readers wait for their archived output.
func heldLogSource(r stateport.Run, selector runlog.Selector, entries []runlog.ContainerLog, raw bool) bool {
	if raw {
		return false
	}
	for _, source := range entries {
		if !liveLogEntry(source, selector) {
			continue
		}
		for _, entry := range r.Admission.Plan.Entries {
			if entry.HoldArmed && stateport.NativePlanPath(admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{entry}}, source.Step) {
				return true
			}
		}
	}
	return false
}

func (l serverLogs) heldTailSource(ctx context.Context, r stateport.Run, request runlog.ReadRequest, entries []runlog.ContainerLog) bool {
	if !request.Filter.Tail {
		return false
	}
	holds, _ := l.owner.native.LiveHolds(ctx, r)
	for _, source := range entries {
		if !liveLogEntry(source, request.Selector) {
			continue
		}
		for _, hold := range holds {
			if hold.State == "held" && hold.NodeID == source.NodeID && hold.PodUID == source.PodUID && hold.Step == source.Step {
				return true
			}
		}
	}
	return false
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
		source, err := l.owner.native.OpenLogPreview(ctx, binding, entry, q.Filter.Tail)
		if err != nil {
			return nil, runlog.Meta{}, err
		}
		defer func() { _ = source.Close() }()
		if q.EarlierFailures {
			return runlog.ReadLiveFailureTail(ctx, source, q.Filter)
		}
		return runlog.ReadLive(ctx, source, q.Filter)
	}
	return nil, runlog.Meta{}, publicerr.New(publicerr.Unavailable, "Live log is unavailable.", "Read the run status and retry the log.", nil)
}

func liveLogEntry(entry runlog.ContainerLog, selector runlog.Selector) bool {
	return entry.State == runlog.Following && entry.Main && entry.NodeID == selector.NodeID && entry.Container == selector.Container
}

// A requested snapshot must explain why it could not read the selected log.
// Keep native transport errors private; they may contain cluster diagnostics.
func liveLogFailure(cause error) error {
	reason := "Live log is unavailable."
	remedy := "Read the run status and retry the log; ask the operator to check Pod log access if it persists."
	switch {
	case errors.Is(cause, context.DeadlineExceeded):
		reason = "Live log read timed out."
	case errors.Is(cause, context.Canceled):
		reason = "Live log read was interrupted."
	case apierrors.IsForbidden(cause), apierrors.IsUnauthorized(cause):
		reason = "Live log access denied."
		remedy = "Ask the operator to restore pods/log access in the run namespace, then retry the log."
	}
	return publicerr.New(publicerr.Unavailable, reason, remedy, cause)
}
