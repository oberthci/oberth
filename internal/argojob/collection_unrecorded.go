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
	return e.visitCollectionPods(ctx, w, func(_ resumePodsClient, p *core.Pod) error {
		if _, recorded := w.Status.Nodes[p.Annotations["workflows.argoproj.io/node-id"]]; recorded {
			return nil
		}
		entries, err := unrecordedPodEntries(w, p)
		if err != nil {
			return err
		}
		if err := e.archivedEntries(ctx, t.binding, entries); err != nil {
			if errors.Is(err, errArchivePending) {
				e.offerCapture(t, captureJob{binding: t.binding, entries: entries})
			}
			return err
		}
		return nil
	})
}
