package argojob

import (
	"context"
	"errors"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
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
		s.lookups[n.ID].pod = nil
		entries, gapErr := s.archiveAbsentNode(ctx, n, s.old[n.ID])
		s.entries = append(s.entries, entries...)
		return gapErr
	}
	// Capture readable snapshots before removing their source, including running
	// sidecars of a final Workflow. Unstarted containers have no output to copy.
	s.pods = withCollectionPod(s.pods, p)
	if err := e.archivedEntries(ctx, s.binding, s.readablePodEntries(n, p)); err != nil {
		return err
	}
	if err := e.deleteCollectionPod(ctx, client, p); err != nil {
		return err
	}
	s.lookups[n.ID].pod = nil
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
	s.lookups[n.ID].pod = p
	if archivePodFinished(p) {
		return nil, errCollectionPending
	}
	return p, nil
}

func (s *collectionScan) removedUnfinishedPod(ctx context.Context, n wf.NodeStatus, p *core.Pod) error {
	entries := slices.Clone(s.old[n.ID])
	for _, entry := range s.podEntries(n, p) {
		if !slices.ContainsFunc(entries, func(old runlog.ContainerLog) bool {
			return old.PodUID == entry.PodUID && old.Container == entry.Container
		}) {
			entries = append(entries, entry)
		}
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
func (e *Executor) deleteCollectedPods(ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow) error {
	return e.visitCollectionPods(ctx, w, func(client resumePodsClient, p *core.Pod) error {
		if _, recorded := w.Status.Nodes[p.Annotations["workflows.argoproj.io/node-id"]]; !recorded {
			entries, err := unrecordedPodEntries(w, p)
			if err != nil {
				return err
			}
			if err := e.archivedEntries(ctx, b, entries); err != nil {
				return err
			}
		}
		return e.deleteCollectionPod(ctx, client, p)
	})
}

func (e *Executor) visitCollectionPods(ctx context.Context, w *wf.Workflow, visit func(resumePodsClient, *core.Pod) error) error {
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
			if err := visit(client, &p); err != nil {
				return err
			}
		}
		if pods.Continue == "" {
			return nil
		}
		options.Continue = pods.Continue
	}
}

func (s *collectionScan) podEntries(n wf.NodeStatus, p *core.Pod) []runlog.ContainerLog {
	return s.selectPodEntries(n, p, false)
}

func (s *collectionScan) readablePodEntries(n wf.NodeStatus, p *core.Pod) []runlog.ContainerLog {
	return s.selectPodEntries(n, p, true)
}

// Collection has confirmed the terminal Pod live. Close tracked sources that
// have no readable output so they cannot keep the archive handoff pending.
func (s *collectionScan) recordUnreadableContainers(ctx context.Context, n wf.NodeStatus, p *core.Pod) error {
	readable := s.readablePodEntries(n, p)
	entries := slices.DeleteFunc(s.podEntries(n, p), func(entry runlog.ContainerLog) bool {
		return slices.ContainsFunc(readable, func(source runlog.ContainerLog) bool { return source.Container == entry.Container })
	})
	if len(entries) == 0 {
		return nil
	}
	if s.executor.config.Logs == nil {
		return errArchivePending
	}
	gap := runlog.Gap{Detail: "The terminal Pod has no readable output for this container."}
	return s.executor.recordCollectionGap(ctx, s.binding.RunID, entries, gap)
}

func (s *collectionScan) selectPodEntries(n wf.NodeStatus, p *core.Pod, readableOnly bool) []runlog.ContainerLog {
	own := authoredContainerStatuses(nodeTemplate(s.workflow, n, admissioncontract.MaxNestingDepth), p)
	statuses := slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses)
	for _, c := range slices.Concat(p.Spec.InitContainers, p.Spec.Containers) {
		if !slices.ContainsFunc(statuses, func(status core.ContainerStatus) bool { return status.Name == c.Name }) {
			statuses = append(statuses, core.ContainerStatus{Name: c.Name})
		}
	}
	if len(statuses) == 0 {
		statuses = []core.ContainerStatus{{Name: "main"}}
	}
	entries := make([]runlog.ContainerLog, 0, len(statuses))
	for _, c := range statuses {
		entry := runlog.ContainerLog{NodeID: n.ID, Step: s.paths[n.ID].name, PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: c.Name, Main: c.Name == "main" || slices.ContainsFunc(own, func(status core.ContainerStatus) bool { return status.Name == c.Name })}
		entry, readable := captureEntry(c, entry, true)
		if !readableOnly || readable {
			entries = append(entries, entry)
		}
	}
	return entries
}
