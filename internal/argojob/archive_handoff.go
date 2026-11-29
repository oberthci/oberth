package argojob

import "context"

// ArchiveStore owns the durable native/log handoff, separately from run verdicts.
type ArchiveStore interface {
	ArchiveReady(context.Context, string, string) (bool, error)
	CompleteArchive(context.Context, string, string, bool) error
}

func (e *Executor) archiveReady(ctx context.Context, t *tracking) (bool, error) {
	if e.config.Archives == nil {
		return false, nil
	}
	return e.config.Archives.ArchiveReady(ctx, t.binding.RunID, t.binding.Workflow.UID)
}

func (e *Executor) handoffArchive(ctx context.Context, t *tracking, empty bool) error {
	if e.config.Archives == nil {
		return errArchivePending
	}
	return e.config.Archives.CompleteArchive(ctx, t.binding.RunID, t.binding.Workflow.UID, empty)
}
