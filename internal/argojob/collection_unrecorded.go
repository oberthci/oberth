package argojob

import (
	"context"
	"errors"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
)

func unrecordedPodNode(p *core.Pod) wf.NodeStatus {
	return wf.NodeStatus{ID: p.Annotations["workflows.argoproj.io/node-id"], Name: p.Annotations["workflows.argoproj.io/node-name"], Type: wf.NodeTypePod}
}

// Unrecorded output is diagnostic: no authored step or main role is inferred.
func unrecordedPodEntries(w *wf.Workflow, p *core.Pod) ([]runlog.ContainerLog, error) {
	n := unrecordedPodNode(p)
	scan := collectionScan{workflow: w}
	entries := scan.readablePodEntries(n, p)
	if len(entries) > 0 && (n.ID == "" || n.Name == "") {
		return nil, errArchivePending
	}
	for i := range entries {
		entries[i].Main = false
	}
	return entries, nil
}

func (e *Executor) archiveUnrecordedPods(ctx context.Context, t *tracking, w *wf.Workflow) error {
	final := e.collectionExpired(t)
	if final {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, captureBudget)
		defer cancel()
	}
	copied := false
	err := e.visitCollectionPods(ctx, w, func(_ resumePodsClient, p *core.Pod) error {
		if _, recorded := w.Status.Nodes[p.Annotations["workflows.argoproj.io/node-id"]]; recorded {
			return nil
		}
		entries, err := unrecordedPodEntries(w, p)
		if err != nil {
			return err
		}
		err = e.archivedEntries(ctx, t.binding, entries)
		if !errors.Is(err, errArchivePending) {
			return err
		}
		if !final {
			e.offerCapture(t, captureJob{binding: t.binding, entries: entries})
			return err
		}
		if e.config.Logs == nil {
			return err
		}
		// Expired dispatch cannot carry this final bounded snapshot. The
		// collection owner attempts it before releasing an incomplete guard.
		for _, entry := range entries {
			if err := e.captureContainer(ctx, t.binding, entry, true); err != nil {
				return err
			}
		}
		copied = true
		return e.archivedEntries(ctx, t.binding, entries)
	})
	if err == nil && copied {
		// New diagnostic receipts reopen the log generation, including after
		// an empty handoff. Commit its updated proof before deleting sources.
		e.config.Logs.KeepFollowing(t.binding.RunID, nil)
		err = e.handoffArchive(ctx, t, false)
	}
	return err
}
