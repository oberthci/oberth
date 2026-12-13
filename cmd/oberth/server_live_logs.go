package main

import (
	"context"
	"errors"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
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

// readArmedLog brings the retained log of a held step up to date for every form
// of read; a byte cursor pages the retained copy without native access.
// A held tail selects earlier failures in the caller's request, as a failed one does.
// Retained cursor metadata survives when an unknown hold has no live tail.
func (l serverLogs) readArmedLog(ctx context.Context, r stateport.Run, selected *runlog.ReadRequest, entries []runlog.ContainerLog) ([]byte, runlog.Meta, error) {
	if selected.Filter.ByteOffset != nil {
		return l.owner.c.logs.Read(ctx, r.ID, *selected)
	}
	held, unknown := l.heldSource(ctx, r, *selected, entries)
	selected.EarlierFailures = selected.EarlierFailures || held && plainTail(selected.Filter)
	request := *selected
	body, meta, err := l.owner.c.logs.Read(ctx, r.ID, request)
	if (held || request.Filter.Tail && !unknown) && err == nil && meta.Follow {
		at := slices.IndexFunc(entries, func(entry runlog.ContainerLog) bool {
			return liveLogEntry(entry, request.Selector) && entry.AssistSequence > 0
		})
		if at >= 0 {
			refreshErr := l.refreshAssistLog(ctx, r, entries[at])
			return l.readRefreshedLog(ctx, r.ID, request, armedLogRead{body: body, meta: meta, err: refreshErr})
		}
	}
	return l.readArmedPreview(ctx, r, request, armedLogRead{body: body, meta: meta, err: err, held: held && request.Filter.Tail, unknown: unknown})
}

// readRefreshedLog reads the retained copy again after its refresh. When that
// failed, a tail reports the failure; other forms keep their retained page.
func (l serverLogs) readRefreshedLog(ctx context.Context, id string, request runlog.ReadRequest, read armedLogRead) ([]byte, runlog.Meta, error) {
	if read.err == nil {
		return l.owner.c.logs.Read(ctx, id, request)
	}
	if request.Filter.Tail {
		return read.body, read.meta, read.err
	}
	return read.body, liveLogMissing(read.meta, read.err), nil
}

type armedLogRead struct {
	body          []byte
	meta          runlog.Meta
	err           error
	held, unknown bool
}

func (l serverLogs) readArmedPreview(ctx context.Context, r stateport.Run, request runlog.ReadRequest, read armedLogRead) ([]byte, runlog.Meta, error) {
	if !liveLogAvailable(request, true, read.meta, read.err) && (!read.unknown || read.err != nil) {
		return read.body, read.meta, read.err
	}
	liveContext := ctx
	if read.unknown {
		var cancel context.CancelFunc
		liveContext, cancel = context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
	}
	live, liveMeta, liveErr := l.readLiveLog(liveContext, r, request)
	if liveErr == nil {
		if read.err == nil {
			return read.body, read.meta, nil
		}
		return live, liveMeta, nil
	}
	if read.unknown && !errors.As(liveErr, new(argojob.ErrLogNotReady)) {
		read.meta.Tail = true
		return read.body, liveLogMissing(read.meta, liveErr), nil
	}
	if read.held {
		return nil, runlog.Meta{}, liveLogFailure(liveErr)
	}
	return read.body, read.meta, read.err
}

// liveLogMissing keeps the retained page and says why newer output is absent.
func liveLogMissing(meta runlog.Meta, cause error) runlog.Meta {
	failure := liveLogFailure(cause)
	meta.Reason, meta.Detail = failure.Reason(), failure.Remedy()
	meta.Follow, meta.Copying, meta.Waiting = false, false, false
	return meta
}

// heldSource reports whether the selected source is held, and for a tail
// whether its hold is unknown: only a tail falls back to a live preview.
func (l serverLogs) heldSource(ctx context.Context, r stateport.Run, request runlog.ReadRequest, entries []runlog.ContainerLog) (bool, bool) {
	holds, err := l.owner.native.LiveHolds(ctx, r)
	for _, source := range entries {
		if !liveLogEntry(source, request.Selector) {
			continue
		}
		if err != nil {
			return false, request.Filter.Tail
		}
		for _, hold := range holds {
			if hold.NodeID == source.NodeID && hold.PodUID == source.PodUID && hold.Step == source.Step {
				return hold.State == "held" && !hold.AvailabilityUnknown, hold.AvailabilityUnknown && request.Filter.Tail
			}
		}
	}
	return false, false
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
func liveLogFailure(cause error) *publicerr.Error {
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

// Refresh the cumulative source through the existing bounded capture and digest cursor.
func (l serverLogs) refreshAssistLog(ctx context.Context, r stateport.Run, entry runlog.ContainerLog) error {
	release, err := apicontract.ReserveNativeLog(ctx)
	if err != nil {
		return err
	}
	defer release()
	binding, found, err := l.owner.native.Find(ctx, r)
	if err != nil {
		return err
	}
	if !found {
		return liveLogFailure(nil)
	}
	source, err := l.owner.native.OpenLog(ctx, binding, entry, false)
	if err != nil {
		return liveLogFailure(err)
	}
	return l.owner.c.logs.Assist(ctx, r.ID, entry, runlog.AssistCapture{Source: source, Sequence: entry.AssistSequence, Refresh: true})
}
