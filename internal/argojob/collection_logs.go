package argojob

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	argoutil "github.com/argoproj/argo-workflows/v4/workflow/util"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (e *Executor) archivedEntries(ctx context.Context, b nativebinding.RunBinding, entries []runlog.ContainerLog) error {
	if len(entries) == 0 {
		return nil
	}
	if e.config.Logs == nil {
		return errArchivePending
	}
	ready, err := e.config.Logs.Archived(ctx, b.RunID, entries)
	if err != nil {
		return err
	}
	if !ready {
		return errArchivePending
	}
	return nil
}

func archivePodFinished(p *core.Pod) bool {
	if p.Status.Phase != core.PodFailed {
		return capturedStatuses(p)
	}
	statuses := slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses)
	if len(statuses) == 0 {
		return false
	}
	return !slices.ContainsFunc(statuses, func(c core.ContainerStatus) bool { return c.State.Running != nil })
}

func (e *Executor) collectionSources(ctx context.Context, t *tracking, w *wf.Workflow) ([]runlog.ContainerLog, []*core.Pod, error) {
	if e.config.Cache == nil {
		return nil, nil, errors.New("step log sources are unavailable")
	}
	pods := e.config.Cache.Pods(w.Name)
	old, err := e.collectionReceipts(ctx, t.binding.RunID)
	if err != nil {
		return nil, pods, err
	}
	if t.collectionPods == nil {
		t.collectionPods = map[string]*collectionPodLookup{}
	}
	scan := collectionScan{executor: e, binding: t.binding, workflow: w, pods: pods, lookups: t.collectionPods, old: old, paths: indexPaths(w)}
	nodes := slices.Collect(maps.Values(w.Status.Nodes))
	slices.SortFunc(nodes, func(a, b wf.NodeStatus) int { return cmp.Compare(a.ID, b.ID) })
	for _, n := range nodes {
		if n.Type != wf.NodeTypePod {
			continue
		}
		if err := scan.node(ctx, n); err != nil {
			return scan.entries, scan.pods, err
		}
	}
	return scan.entries, scan.pods, nil
}

type collectionPodLookup struct {
	pod          *core.Pod
	cacheVersion string
}

type collectionScan struct {
	executor *Executor
	binding  nativebinding.RunBinding
	workflow *wf.Workflow
	pods     []*core.Pod
	lookups  map[string]*collectionPodLookup
	entries  []runlog.ContainerLog
	reads    int
	old      map[string][]runlog.ContainerLog
	paths    nativePaths
}

func (s *collectionScan) sourceLookup(n wf.NodeStatus) (*collectionPodLookup, bool) {
	if s.lookups == nil {
		s.lookups = map[string]*collectionPodLookup{}
	}
	lookup, known := s.lookups[n.ID]
	if !known {
		lookup = &collectionPodLookup{}
	}
	// An unchanged informer snapshot cannot undo a live refresh or absence check.
	if cached := boundPod(s.workflow, n, s.pods); cached != nil && (!known || cached.ResourceVersion != lookup.cacheVersion) {
		lookup = &collectionPodLookup{pod: cached, cacheVersion: cached.ResourceVersion}
		known = false
	}
	return lookup, known
}

func (s *collectionScan) node(ctx context.Context, n wf.NodeStatus) error {
	e, w := s.executor, s.workflow
	lookup, known := s.sourceLookup(n)
	p := lookup.pod
	if capturedNode(w, n, p, s.old[n.ID]) {
		s.entries = append(s.entries, s.old[n.ID]...)
		return nil
	}
	// A terminal failed Pod can omit unstarted containers or leave them waiting.
	// Confirm it live before deciding which sources have no logs to archive.
	if !known && collectionNeedsPod(p) {
		if s.reads >= collectionBatch {
			return errCollectionPending
		}
		s.reads++
		var err error
		p, err = e.collectionPod(ctx, w, n, s.pods)
		if err != nil {
			return err
		}
	}
	// Retain source lookup results across bounded passes of this collection only.
	lookup.pod = p
	s.lookups[n.ID] = lookup
	if p == nil {
		missing, err := s.archiveAbsentNode(ctx, n, s.old[n.ID])
		s.entries = append(s.entries, missing...)
		return err
	}
	s.pods = withCollectionPod(s.pods, p)
	if !archivePodFinished(p) {
		return s.unfinishedPod(ctx, n, p)
	}
	s.entries = append(s.entries, s.readablePodEntries(n, p)...)
	return s.recordUnreadableContainers(ctx, n, p)
}

func withCollectionPod(pods []*core.Pod, p *core.Pod) []*core.Pod {
	at := slices.IndexFunc(pods, func(old *core.Pod) bool { return old.UID == p.UID })
	if at >= 0 {
		pods[at] = p
		return pods
	}
	return append(pods, p)
}

func capturedNode(w *wf.Workflow, n wf.NodeStatus, p *core.Pod, entries []runlog.ContainerLog) bool {
	if p == nil || archivePodFinished(p) || !capturedPodContainers(p, entries) {
		return false
	}
	return (n.Fulfilled() || terminalWorkflow(w)) && len(entries) > 0 && !slices.ContainsFunc(entries, func(e runlog.ContainerLog) bool {
		return e.State != runlog.Captured || e.PodUID != string(p.UID)
	})
}

func capturedPodContainers(p *core.Pod, entries []runlog.ContainerLog) bool {
	for _, c := range slices.Concat(p.Spec.InitContainers, p.Spec.Containers) {
		if !slices.ContainsFunc(entries, func(entry runlog.ContainerLog) bool {
			return entry.Container == c.Name && entry.PodUID == string(p.UID) && entry.State == runlog.Captured
		}) {
			return false
		}
	}
	return true
}

func (e *Executor) collectionReceipts(ctx context.Context, id string) (map[string][]runlog.ContainerLog, error) {
	byNode := map[string][]runlog.ContainerLog{}
	if e.config.Logs == nil {
		return byNode, nil
	}
	entries, err := e.config.Logs.Containers(ctx, id)
	for _, entry := range entries {
		byNode[entry.NodeID] = append(byNode[entry.NodeID], entry)
	}
	return byNode, err
}

// A Failed Pod without any status (kubelet rejection) is no handoff
// candidate; the unfinished Pod path settles it.
func collectionNeedsPod(p *core.Pod) bool {
	if p == nil || p.Status.Phase != core.PodFailed {
		return p == nil
	}
	statuses := slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses)
	return len(statuses) > 0 && slices.ContainsFunc(slices.Concat(p.Spec.InitContainers, p.Spec.Containers), func(c core.Container) bool {
		return !slices.ContainsFunc(statuses, func(s core.ContainerStatus) bool {
			return s.Name == c.Name && (s.State.Running != nil || s.State.Terminated != nil)
		})
	})
}

func (e *Executor) collectionPod(ctx context.Context, w *wf.Workflow, n wf.NodeStatus, pods []*core.Pod) (*core.Pod, error) {
	p := boundPod(w, n, pods)
	if !collectionNeedsPod(p) {
		return p, nil
	}
	if e.config.Pods == nil {
		return nil, errors.New("step log sources are unavailable")
	}
	if err := e.collectionRead(ctx); err != nil {
		return nil, err
	}
	if p == nil {
		return e.lookupBoundPod(ctx, w, n)
	}
	live, err := e.config.Pods.Get(ctx, p.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !podOwned(w, n, live) || live.UID != p.UID {
		return nil, ownership(nil)
	}
	if !archivePodFinished(live) {
		return nil, errCollectionPending
	}
	return live, nil
}

func (e *Executor) lookupBoundPod(ctx context.Context, w *wf.Workflow, n wf.NodeStatus) (*core.Pod, error) {
	for _, name := range nativePodNames(w, n) {
		p, err := e.config.Pods.Get(ctx, name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !podOwned(w, n, p) {
			return nil, ownership(nil)
		}
		return p, nil
	}
	return nil, nil
}

// A postponed child also misses Argo's pod-name-format stamp. Its Pod may
// already exist under either native convention; never stamp our local default
// onto it. Both bounded candidates still require exact native Pod ownership.
func nativePodNames(w *wf.Workflow, n wf.NodeStatus) []string {
	version := argoutil.GetWorkflowPodNameVersion(w)
	name := argoutil.GeneratePodName(w.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, version)
	names := []string{name}
	if w.Labels[nativebinding.NativeCronLabel] == "" || w.Annotations[common.AnnotationKeyPodNameVersion] != "" {
		return names
	}
	alternate := argoutil.PodNameV1
	if version == alternate {
		alternate = argoutil.PodNameV2
	}
	other := argoutil.GeneratePodName(w.Name, n.Name, argoutil.GetTemplateFromNode(n), n.ID, alternate)
	if other != name {
		names = append(names, other)
	}
	return names
}

func (s *collectionScan) archiveAbsentNode(ctx context.Context, n wf.NodeStatus, entries []runlog.ContainerLog) ([]runlog.ContainerLog, error) {
	e, b, w := s.executor, s.binding, s.workflow
	if !n.Fulfilled() && !terminalWorkflow(w) || e.config.Logs == nil {
		return nil, errors.New("step log source is not settled")
	}
	gap := runlog.Gap{Reason: runlog.PodMissing, Detail: "The terminal step's Pod is absent from the API."}
	if len(entries) == 0 {
		entries = []runlog.ContainerLog{{NodeID: n.ID, Step: s.paths[n.ID].name, Namespace: w.Namespace, PodName: n.ID, PodUID: "absent-" + n.ID, Container: "main", Main: true}}
		if nodeNeverRan(n) {
			gap = runlog.Gap{Reason: runlog.NotRun}
		}
	}
	if err := e.recordCollectionGap(ctx, b.RunID, entries, gap); err != nil {
		return nil, err
	}
	return entries, nil
}

// A committed handoff preserves run evidence. Cleanup can still discover
// unrecorded log sources that need capture before their Pods can be deleted.
func (e *Executor) observeArchive(ctx context.Context, t *tracking) error {
	if t.binding.RepositoryID == 0 {
		if err := e.bindCollection(ctx, t); err != nil {
			return err
		}
	}
	ready, err := e.archiveReady(ctx, t)
	if err != nil {
		return err
	}
	return e.observeArchiveSource(ctx, t, ready)
}

func (e *Executor) observeArchiveSource(ctx context.Context, t *tracking, ready bool) error {
	if err := e.collectionRead(ctx); err != nil {
		return err
	}
	w, err := e.Adopt(ctx, t.binding)
	if errors.As(err, new(ErrAbsent)) {
		if ready {
			e.dropPatch(ctx, t)
			t.settled = true
			return nil
		}
		return errArchivePending
	}
	if err != nil {
		return err
	}
	if !terminalWorkflow(w) {
		return errArchivePending
	}
	if ready {
		if err := e.archiveUnrecordedPods(ctx, t, w); err != nil {
			if e.collectionExpired(t) {
				return errors.Join(errFinalCollectionCapture, err)
			}
			return err
		}
		return e.settleArchive(ctx, t, w)
	}
	return e.collectArchive(ctx, t, w)
}

func (e *Executor) collectArchive(ctx context.Context, t *tracking, w *wf.Workflow) error {
	if err := packer.DecompressWorkflow(ctx, w); err != nil {
		return err
	}
	if w.Status.OffloadNodeStatusVersion != "" {
		return errors.New("native nodes are not available")
	}
	entries, pods, err := e.collectionSources(ctx, t, w)
	e.capture(ctx, t, w, pods)
	if err != nil {
		return err
	}
	if err = e.archivedEntries(ctx, t.binding, entries); err != nil {
		return err
	}
	if err := e.archiveUnrecordedPods(ctx, t, w); err != nil {
		return err
	}
	if err := e.recordCollected(ctx, t, w, pods); err != nil {
		return err
	}
	if err := e.handoffArchive(ctx, t, len(entries) == 0); err != nil {
		return err
	}
	return e.settleArchive(ctx, t, w)
}

func (e *Executor) settleArchive(ctx context.Context, t *tracking, w *wf.Workflow) error {
	e.dropPatch(ctx, t)
	if collectionAllowed(w, t.historical) {
		if err := e.releaseCollected(ctx, t.binding, w); err != nil {
			return err
		}
	} else if err := e.recordResumeAvailability(ctx, t.binding, w); err != nil {
		return err
	}
	t.settled = true
	return nil
}
