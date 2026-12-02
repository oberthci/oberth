package argojob

import (
	"context"
	"errors"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (s *collectionScan) unfinishedPod(ctx context.Context, n wf.NodeStatus, cached *core.Pod) error {
	e := s.executor
	client, ok := e.config.Pods.(resumePodsClient)
	if !ok || e.config.Logs == nil {
		return errArchivePending
	}
	owner := e
	if e.live != nil {
		owner = e.live
	}
	owner.resumeMu.Lock()
	defer owner.resumeMu.Unlock()
	if s.reads >= collectionBatch {
		return errCollectionPending
	}
	s.reads++
	if err := e.collectionRead(ctx); err != nil {
		return err
	}
	p, err := s.liveUnfinishedPod(ctx, n, cached)
	if err != nil {
		return err
	}
	if p == nil {
		entries, gapErr := s.archiveAbsentNode(ctx, n, s.old[n.ID])
		s.entries = append(s.entries, entries...)
		return gapErr
	}
	if err := e.deleteCollectionPod(ctx, client, p); err != nil {
		return err
	}
	s.pods = slices.DeleteFunc(s.pods, func(old *core.Pod) bool { return old.UID == p.UID })
	return s.removedUnfinishedPod(ctx, n, p)
}

func (s *collectionScan) liveUnfinishedPod(ctx context.Context, n wf.NodeStatus, cached *core.Pod) (*core.Pod, error) {
	e := s.executor
	w, err := e.config.Workflows.Get(ctx, s.workflow.Name, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if err := e.verifyObserved(ctx, s.binding, w); err != nil {
		return nil, err
	}
	if !terminalWorkflow(w) {
		return nil, errArchivePending
	}
	if err := e.collectionRead(ctx); err != nil {
		return nil, err
	}
	p, err := e.config.Pods.Get(ctx, cached.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !podOwned(w, n, p) || p.UID != cached.UID {
		return nil, ownership(nil)
	}
	if archivePodFinished(p) {
		return nil, errCollectionPending
	}
	return p, nil
}

func (s *collectionScan) removedUnfinishedPod(ctx context.Context, n wf.NodeStatus, p *core.Pod) error {
	entries := s.old[n.ID]
	if len(entries) == 0 {
		entries = []runlog.ContainerLog{{NodeID: n.ID, Step: s.paths[n.ID].name, PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: "main", Main: true}}
	}
	gap := runlog.Gap{Reason: runlog.PodMissing, Detail: "Unfinished Pod removed after Workflow completion."}
	if podUnstarted(p) {
		gap = runlog.Gap{Reason: runlog.NotRun}
	}
	if err := s.executor.recordCollectionGap(ctx, s.binding.RunID, entries, gap); err != nil {
		return err
	}
	s.entries = append(s.entries, entries...)
	return nil
}

func (e *Executor) recordCollectionGap(ctx context.Context, id string, entries []runlog.ContainerLog, gap runlog.Gap) error {
	for _, entry := range entries {
		if entry.State == runlog.Captured {
			continue
		}
		if err := e.config.Logs.RecordGap(ctx, id, entry, gap); err != nil {
			return err
		}
	}
	return nil
}

func podUnstarted(p *core.Pod) bool {
	return p.Status.Phase == core.PodPending && p.Spec.NodeName == "" && len(p.Status.InitContainerStatuses)+len(p.Status.ContainerStatuses) == 0
}

func nodeNeverRan(n wf.NodeStatus) bool {
	return n.Fulfilled() && n.HostNodeName == "" && n.Phase != wf.NodeSucceeded && (n.Outputs == nil || n.Outputs.ExitCode == nil)
}

func (e *Executor) deleteCollectionPod(ctx context.Context, client resumePodsClient, p *core.Pod) error {
	if err := e.collectionRead(ctx); err != nil {
		return err
	}
	err := client.Delete(ctx, p.Name, meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// Archive handoff precedes dependent deletion. Workflow TTL alone retains failed
// Pods for a day; native Pod GC also skips unfulfilled nodes of finished runs.
func (e *Executor) deleteCollectedPods(ctx context.Context, w *wf.Workflow) error {
	client, ok := e.config.Pods.(resumePodsClient)
	if !ok {
		return errors.New("step Pod cleanup is unavailable")
	}
	options := meta.ListOptions{LabelSelector: "workflows.argoproj.io/workflow=" + w.Name, Limit: collectionBatch}
	for {
		if err := e.collectionRead(ctx); err != nil {
			return err
		}
		pods, err := client.List(ctx, options)
		if err != nil {
			return err
		}
		for _, p := range pods.Items {
			if p.Namespace != w.Namespace || !controlledBy(w, &p) {
				continue
			}
			if err := e.deleteCollectionPod(ctx, client, &p); err != nil {
				return err
			}
		}
		if pods.Continue == "" {
			return nil
		}
		options.Continue = pods.Continue
	}
}
