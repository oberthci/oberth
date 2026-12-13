package argojob

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"io"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"maps"
	"slices"
	"sort"
	"sync"
	"time"
)

func boundPod(w *wf.Workflow, n wf.NodeStatus, pods []*core.Pod) *core.Pod {
	var found *core.Pod
	for _, p := range pods {
		if !podOwned(w, n, p) {
			continue
		}
		if found != nil && found.UID != p.UID {
			return nil
		}
		found = p
	}
	return found
}
func podOwned(w *wf.Workflow, n wf.NodeStatus, p *core.Pod) bool {
	return p != nil && podIdentity(w, n, p) && controlledBy(w, p)
}

func controlledBy(w *wf.Workflow, p *core.Pod) bool {
	owner := meta.GetControllerOf(p)
	controllers := 0
	for _, o := range p.OwnerReferences {
		if o.Controller != nil && *o.Controller {
			controllers++
		}
	}
	return controllers == 1 && owner != nil && owner.Kind == "Workflow" && owner.APIVersion == "argoproj.io/v1alpha1" && owner.Name == w.Name && owner.UID == w.UID
}

// OpenLog verifies exact Workflow, node and physical Pod before and after opening.
func (e *Executor) OpenLog(ctx context.Context, b nativebinding.RunBinding, entry runlog.ContainerLog, follow bool) (io.ReadCloser, error) {
	return e.openLog(ctx, b, entry, logReadOptions{follow: follow})
}

type sourceLog struct {
	io.ReadCloser
	restartCount int32
}

func (s sourceLog) LogRestartCount() int32 { return s.restartCount }

type positionalSourceLog struct {
	sourceLog
	io.ReaderAt
}

func logRestartCount(p *core.Pod, container string) int32 {
	for _, status := range slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses) {
		if status.Name == container {
			return status.RestartCount
		}
	}
	return 0
}

// OpenLogPreview requires a ready container in addition to the live binding.
// Log access depends on source ownership, independently of pods/exec access.
func (e *Executor) OpenLogPreview(ctx context.Context, b nativebinding.RunBinding, entry runlog.ContainerLog, tail bool) (io.ReadCloser, error) {
	// Verify only the selected source; sibling holds cannot authorize its log.
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: b.RunID, Step: entry.Step, NodeID: entry.NodeID, PodUID: entry.PodUID}, PodName: entry.PodName}
	if err := e.verifyHold(ctx, b, h); err != nil {
		return nil, err
	}
	return e.openLog(ctx, b, entry, logReadOptions{preview: true, tail: tail})
}

// ErrLogNotReady distinguishes a pending preview from a failed log transport.
type ErrLogNotReady struct{}

func (ErrLogNotReady) Error() string { return "log preview is not ready" }

type logReadOptions struct{ follow, collection, preview, tail bool }

func (o logReadOptions) podLogs(container string) core.PodLogOptions {
	options := core.PodLogOptions{Container: container, Follow: o.follow}
	if o.tail {
		// Keep the byte bound in ReadLive: native LimitBytes may return less
		// than requested, making a truncated prefix indistinguishable from EOF.
		options.TailLines = new(int64(10000))
	}
	return options
}

func (o logReadOptions) ready(p *core.Pod, container string) bool {
	return !o.preview || p != nil && slices.ContainsFunc(p.Status.ContainerStatuses, func(c core.ContainerStatus) bool {
		return c.Name == container && c.State.Running != nil && c.Ready
	})
}

func (e *Executor) unpackedLog(ctx context.Context, b nativebinding.RunBinding, options logReadOptions) (*wf.Workflow, error) {
	// Verified live reads need the same versioned graph as hold discovery.
	// Terminal collection retains its owned-Pod fallback without that graph.
	if options.collection {
		return e.unpacked(ctx, b)
	}
	return e.unpackedHold(ctx, b)
}

func (e *Executor) openLog(ctx context.Context, b nativebinding.RunBinding, entry runlog.ContainerLog, options logReadOptions) (io.ReadCloser, error) {
	if err := e.logReadBudget(ctx, options.collection); err != nil {
		return nil, err
	}
	w, err := e.unpackedLog(ctx, b, options)
	if err != nil {
		return nil, err
	}
	if err := e.logReadBudget(ctx, options.collection); err != nil {
		return nil, err
	}
	p, err := e.config.Pods.Get(ctx, entry.PodName, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	n, ok := logSourceNode(w, p, entry, options.collection)
	if !ok || !logBinding(w, n, p, entry) {
		return nil, ownership(nil)
	}
	if !options.ready(p, entry.Container) {
		return nil, unavailable(ErrLogNotReady{})
	}
	if err := e.logReadBudget(ctx, options.collection); err != nil {
		return nil, err
	}
	stream, err := e.config.Pods.Logs(ctx, p.Name, options.podLogs(entry.Container))
	if err != nil {
		return nil, err
	}
	if err := e.confirmLogStream(ctx, logTarget{w: w, node: n, pod: p.Name, entry: entry, restartCount: logRestartCount(p, entry.Container)}, options); err != nil {
		_ = stream.Close()
		return nil, err
	}
	source := sourceLog{ReadCloser: stream, restartCount: logRestartCount(p, entry.Container)}
	if positional, ok := stream.(io.ReaderAt); ok {
		return positionalSourceLog{sourceLog: source, ReaderAt: positional}, nil
	}
	return source, nil
}

type logTarget struct {
	w            *wf.Workflow
	node         wf.NodeStatus
	pod          string
	entry        runlog.ContainerLog
	restartCount int32
}

// confirmLogStream re-verifies the binding and readiness after the stream opened.
func (e *Executor) confirmLogStream(ctx context.Context, t logTarget, options logReadOptions) error {
	if err := e.logReadBudget(ctx, options.collection); err != nil {
		return err
	}
	again, err := e.config.Pods.Get(ctx, t.pod, meta.GetOptions{})
	if err != nil || !logBinding(t.w, t.node, again, t.entry) || logRestartCount(again, t.entry.Container) != t.restartCount {
		return ownership(err)
	}
	if !options.ready(again, t.entry.Container) {
		return unavailable(ErrLogNotReady{})
	}
	return nil
}

func logSourceNode(w *wf.Workflow, p *core.Pod, entry runlog.ContainerLog, collection bool) (wf.NodeStatus, bool) {
	if n, ok := w.Status.Nodes[entry.NodeID]; ok {
		return n, true
	}
	if !collection || !terminalWorkflow(w) {
		return wf.NodeStatus{}, false
	}
	n := unrecordedPodNode(p)
	return n, n.ID != "" && n.Name != "" && n.ID == entry.NodeID
}

func (e *Executor) logReadBudget(ctx context.Context, collection bool) error {
	if collection {
		return e.collectionRead(ctx)
	}
	return nil
}
func logBinding(w *wf.Workflow, n wf.NodeStatus, p *core.Pod, entry runlog.ContainerLog) bool {
	if !podOwned(w, n, p) || string(p.UID) != entry.PodUID || p.Name != entry.PodName || p.Namespace != entry.Namespace {
		return false
	}
	return slices.ContainsFunc(slices.Concat(p.Spec.InitContainers, p.Spec.Containers), func(c core.Container) bool { return c.Name == entry.Container })
}

// LogStore archives final container snapshots and verifies their durable receipts.
type LogStore interface {
	Assist(context.Context, string, runlog.ContainerLog, runlog.AssistCapture) error
	ReserveFinal(context.Context, string, runlog.ContainerLog) (*runlog.Reservation, error)
	Archived(context.Context, string, []runlog.ContainerLog) (bool, error)
	Containers(context.Context, string) ([]runlog.ContainerLog, error)
	RecordGap(context.Context, string, runlog.ContainerLog, runlog.Gap) error
	Track(context.Context, string, []runlog.ContainerLog) error
	KeepFollowing(string, []runlog.ContainerLog)
}

func (e *Executor) capture(ctx context.Context, t *tracking, w *wf.Workflow, pods []*core.Pod) {
	if e.config.Logs == nil {
		return
	}
	archived, err := e.archivedSources(ctx, t)
	if err != nil {
		e.logError(ctx, t.binding.RunID, err)
		return
	}
	paths := indexPaths(w)
	jobs := map[string][]runlog.ContainerLog{}
	live := []runlog.ContainerLog{}
	nodes := slices.Collect(maps.Values(w.Status.Nodes))
	sort.Slice(nodes, func(i, j int) bool { return paths.less(nodes[i], nodes[j]) })
	for _, n := range nodes {
		p := boundPod(w, n, pods)
		if p == nil {
			continue
		}
		own := authoredContainerStatuses(nodeTemplate(w, n, admissioncontract.MaxNestingDepth), p)
		for _, c := range append(append([]core.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
			if archived[string(p.UID)+"/"+c.Name] {
				continue
			}
			entry := runlog.ContainerLog{NodeID: n.ID, Step: paths[n.ID].name, PodUID: string(p.UID), PodName: p.Name, Namespace: p.Namespace, Container: c.Name, Main: slices.ContainsFunc(own, func(status core.ContainerStatus) bool { return status.Name == c.Name })}
			entry, ready := captureEntry(c, entry, t.archiveOnly && terminalWorkflow(w))
			live = append(live, entry)
			if ready {
				jobs[paths[n.ID].name] = append(jobs[paths[n.ID].name], entry)
			}
		}
	}
	if len(live) > 0 {
		if err := e.config.Logs.Track(ctx, t.binding.RunID, live); err != nil {
			e.logError(ctx, t.binding.RunID, err)
		}
	}
	e.config.Logs.KeepFollowing(t.binding.RunID, live)
	for _, entries := range jobs {
		e.offerCapture(t, captureJob{binding: t.binding, entries: entries})
	}
}

func captureEntry(c core.ContainerStatus, entry runlog.ContainerLog, collection bool) (runlog.ContainerLog, bool) {
	if c.State.Terminated != nil {
		entry.FinalExit = new(int(c.State.Terminated.ExitCode))
		return entry, true
	}
	// Kubelet can read the last terminated instance while its replacement waits.
	// A final Workflow collects that source without claiming a final exit.
	last := c.LastTerminationState.Terminated
	if c.State.Running != nil || collection && last != nil && last.ContainerID != "" {
		entry.State = runlog.Following
		return entry, collection
	}
	return entry, false
}

func (e *Executor) archivedSources(ctx context.Context, t *tracking) (map[string]bool, error) {
	if !t.archiveOnly {
		return nil, nil
	}
	entries, err := e.config.Logs.Containers(ctx, t.binding.RunID)
	if err != nil {
		return nil, err
	}
	archived := map[string]bool{}
	for _, entry := range entries {
		if entry.State == runlog.Captured {
			archived[entry.PodUID+"/"+entry.Container] = true
		}
	}
	return archived, nil
}

func (e *Executor) captureContainer(ctx context.Context, b nativebinding.RunBinding, entry runlog.ContainerLog, collection bool) error {
	key := "log/" + entry.PodUID + "/" + entry.Container
	defer e.config.RateLimiter.Forget(key)
	retry := func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(e.config.RateLimiter.When(key)):
			return nil
		}
	}
	return runlog.Archive(ctx, e.config.Logs, runlog.SourceCapture{RunID: b.RunID, Container: entry, Open: func(ctx context.Context) (io.ReadCloser, error) {
		return e.openLog(ctx, b, entry, logReadOptions{collection: collection})
	}, Retry: retry})
}

func podIdentity(w *wf.Workflow, n wf.NodeStatus, p *core.Pod) bool {
	return p.UID != "" && p.Namespace == w.Namespace && p.Labels["workflows.argoproj.io/workflow"] == w.Name && p.Annotations["workflows.argoproj.io/node-id"] == n.ID && p.Annotations["workflows.argoproj.io/node-name"] == n.Name
}

const captureBudget, captureWorkers = 30 * time.Second, 2

type captureJob struct {
	binding nativebinding.RunBinding
	entries []runlog.ContainerLog
	until   time.Time
	origin  *tracking
}

func (e *Executor) startCaptures(ctx context.Context) <-chan struct{} {
	return e.startCaptureWorkers(ctx, captureWorkers)
}

func (e *Executor) startCaptureWorkers(ctx context.Context, count int) <-chan struct{} {
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range count {
		wg.Go(func() {
			for ctx.Err() == nil {
				if job, ok := e.nextCapture(); ok {
					e.captureBatch(ctx, job)
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-e.captureReady:
				}
			}
		})
	}
	go func() { wg.Wait(); close(done) }()
	return done
}
func (e *Executor) captureBatch(ctx context.Context, job captureJob) {
	var failed []runlog.ContainerLog
	defer func() { e.captured(job, failed) }()
	budget := captureBudget
	if !job.until.IsZero() {
		budget = min(budget, job.until.Sub(e.config.Now()))
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	for _, entry := range job.entries {
		if err := e.captureContainer(ctx, job.binding, entry, job.origin != nil && job.origin.archiveOnly); err != nil {
			e.logError(ctx, job.binding.RunID, err)
			failed = append(failed, entry)
		}
	}
}
func podCoverage(w *wf.Workflow, pods []*core.Pod) bool {
	for _, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod {
			continue
		}
		p := boundPod(w, n, pods)
		if p == nil || !capturedStatuses(p) {
			return false
		}
	}
	return w.Status.OffloadNodeStatusVersion == ""
}
func capturedStatuses(p *core.Pod) bool {
	ended := map[string]bool{}
	for _, s := range append(append([]core.ContainerStatus{}, p.Status.InitContainerStatuses...), p.Status.ContainerStatuses...) {
		ended[s.Name] = s.State.Terminated != nil
	}
	return !slices.ContainsFunc(slices.Concat(p.Spec.InitContainers, p.Spec.Containers), func(c core.Container) bool { return !ended[c.Name] })
}
