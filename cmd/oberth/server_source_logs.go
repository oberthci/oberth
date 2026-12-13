package main

import (
	"context"
	"github.com/oberthci/oberth/internal/service"
	"io"
	"strings"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
)

func (l serverLogs) readSourceLogs(ctx context.Context, run stateport.Run, q apicontract.RunLogsArgs) (apicontract.LogResult, error) {
	if invalidSourceRequest(q) {
		return apicontract.LogResult{}, publicerr.New(publicerr.InvalidInput, "Source cursor needs a container.", "Select node_id and container; omit raw, tail and byte_offset when using source_offset.", nil)
	}
	if q.SourceClose {
		return apicontract.LogResult{ID: run.ID}, l.owner.sources.closeOwned(run.ID, q)
	}
	q.SourceStopped = q.SourceStopped || logRunFinished(run.RunSummary)
	entry, err := l.sourceLogEntry(ctx, run, &q)
	if err != nil {
		return apicontract.LogResult{}, err
	}
	if err := sourceCursorChanged(q, entry); err != nil {
		return apicontract.LogResult{}, err
	}
	read := sourceRead{run: run, entry: entry, args: q}
	if entry.State == runlog.Following || strings.Contains(q.SourceUID, "~") {
		return l.readNativeSource(ctx, read)
	}

	return l.readArchivedSource(ctx, read)
}

func (l serverLogs) readNativeSource(ctx context.Context, read sourceRead) (apicontract.LogResult, error) {
	open := func(ctx context.Context, follow bool) (io.ReadCloser, error) {
		if !read.native() {
			return l.openSourceLog(ctx, read.run, read.entry)
		}
		binding, found, err := l.owner.native.Find(ctx, read.run)
		if err != nil {
			return nil, err
		}
		if !found {
			source, err := l.openSourceLog(ctx, read.run, read.entry)
			return retainedSource{source}, err
		}
		return l.owner.native.OpenLogCursor(ctx, binding, read.entry, follow)
	}
	session, err := l.owner.sources.session(ctx, read, open)
	if err != nil {
		return apicontract.LogResult{}, err
	}
	out, err := session.page(ctx, read, open)
	if err != nil {
		p := publicerr.Classify(err)
		if p.ID == "log_source_changed" {
			if read.args.SourceUID == "" {
				return session.resetResult(read), nil
			}
		} else {
			closeArgs := read.args
			closeArgs.SourceUID = session.uid
			_ = l.owner.sources.closeOwned(read.run.ID, closeArgs)
		}
	}
	return out, err
}

type retainedSource struct{ io.ReadCloser }

func (s retainedSource) ReadAt(p []byte, offset int64) (int, error) {
	if source, ok := s.ReadCloser.(io.ReaderAt); ok {
		return source.ReadAt(p, offset)
	}
	// An uncaptured source has only an empty retained reader.
	return 0, io.EOF
}

func (l serverLogs) readArchivedSource(ctx context.Context, read sourceRead) (apicontract.LogResult, error) {
	source, err := l.openSourceLog(ctx, read.run, read.entry)
	if err != nil {
		return apicontract.LogResult{}, liveLogFailure(err)
	}
	defer func() { _ = source.Close() }()
	filter := logRequest(read.args).Filter
	filter.ByteOffset = read.args.SourceOffset
	body, meta, err := runlog.ReadSource(ctx, source, filter, read.entry.State == runlog.Captured)
	meta.Copying = read.entry.State == runlog.Copying
	meta.SourceUID, meta.FollowGeneration = read.entry.PodUID, read.entry.SourceGeneration
	return sourceResult(read, body, meta), err
}

func sourceResult(read sourceRead, body []byte, meta runlog.Meta) apicontract.LogResult {
	meta.Reason, meta.Detail = read.entry.Reason, read.entry.Detail
	selector := logRequest(read.args).Selector
	selector.Step = read.entry.Step
	return apicontract.LogResult{Selection: selector, ID: read.run.ID, Content: string(body), Meta: meta, Containers: []apicontract.Container{{NodeID: read.entry.NodeID, PodName: read.entry.PodName, Container: read.entry.Container}}}
}

func invalidSourceRequest(q apicontract.RunLogsArgs) bool {
	return q.NodeID == "" || q.Container == "" || q.Raw || tailSnapshot(q) || q.ByteOffset != nil
}

func sourceCursorChanged(q apicontract.RunLogsArgs, entry runlog.ContainerLog) error {
	pod, _, session := strings.Cut(q.SourceUID, "~")
	if pod != "" && pod != entry.PodUID {
		return sourceChanged(true)
	}
	if !session && q.SourceGeneration != nil && *q.SourceGeneration != entry.SourceGeneration {
		return sourceChanged(q.SourceUID != "")
	}
	return nil
}

func (l serverLogs) sourceLogEntry(ctx context.Context, run stateport.Run, q *apicontract.RunLogsArgs) (runlog.ContainerLog, error) {
	steps, err := l.owner.c.store.Steps(ctx, run.ID)
	if err != nil {
		return runlog.ContainerLog{}, err
	}
	request := selectPlannedStep(run, steps, logRequest(*q))
	for _, step := range steps {
		if stopped, _ := service.SourceStepStop(step, q.NodeID); stopped {
			q.SourceStopped = true
		}
	}
	entries, err := l.owner.c.logs.Containers(ctx, run.ID)
	if err != nil {
		return runlog.ContainerLog{}, err
	}
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		if entry.NodeID == q.NodeID && entry.Container == q.Container && (!request.Selector.StepSet || entry.Step == request.Selector.Step) {
			return entry, nil
		}
	}
	return runlog.ContainerLog{}, publicerr.New(publicerr.NotFound, "Log source is unavailable.", "Read the run status and select its current container.", nil)
}

func (l serverLogs) openSourceLog(ctx context.Context, run stateport.Run, entry runlog.ContainerLog) (io.ReadCloser, error) {

	source, err := l.owner.c.logs.OpenSource(ctx, run.ID, entry)
	if entry.State != runlog.Captured && publicerr.Classify(err).Code() == publicerr.InvalidTransition {
		return io.NopCloser(strings.NewReader("")), nil
	}
	return source, err
}
