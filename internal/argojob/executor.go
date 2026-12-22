package argojob

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"golang.org/x/time/rate"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/workqueue"
)

// PatchRequest carries a fenced native JSON patch.
type PatchRequest struct {
	Name string
	Body []byte
}

// Workflows creates, reads and patches one namespace's Workflows.
type Workflows interface {
	Create(context.Context, *wf.Workflow, meta.CreateOptions) (*wf.Workflow, error)
	Get(context.Context, string, meta.GetOptions) (*wf.Workflow, error)
	Patch(context.Context, PatchRequest) (*wf.Workflow, error)
}

// TaskResults reads the executor's outputs before controller reconciliation.
type TaskResults interface {
	Get(context.Context, string, meta.GetOptions) (*wf.WorkflowTaskResult, error)
}

// OffloadedNodes reads Argo's immutable node snapshot by Workflow UID and
// offload version. Argo's OffloadNodeStatusRepo implements this read port.
type OffloadedNodes interface {
	Get(context.Context, string, string) (wf.Nodes, error)
}

// Accounts reads and creates the namespace-scoped accounts admission names.
type Accounts interface {
	Get(context.Context, string, meta.GetOptions) (*core.ServiceAccount, error)
	Create(context.Context, *core.ServiceAccount, meta.CreateOptions) (*core.ServiceAccount, error)
}

// Pods supplies live ownership reads, exec and log streams.
type Pods interface {
	Get(context.Context, string, meta.GetOptions) (*core.Pod, error)
	Exec(context.Context, ExecRequest) error
	Logs(context.Context, string, core.PodLogOptions) (io.ReadCloser, error)
}

type ExecRequest struct {
	Pod, Container string
	Command        []string
	In             io.Reader
	Out, Err       io.Writer
}

// Cache supplies copied observations; membership grants no authority.
type Cache interface {
	Workflow(string) (*wf.Workflow, bool)
	Pods(string) []*core.Pod
	OnChange(func(string))
}

// Metrics holds native observation counters without per-run metric labels.
type Metrics struct{ IncompleteEvidence atomic.Uint64 }

// NativeClients lets collection use a transport budget separate from live work.
type NativeClients struct {
	Workflows Workflows
	Pods      Pods
}

// VolumeClaims reads the pending Pod's namespace-scoped claim binding.
type VolumeClaims interface {
	Get(context.Context, string, meta.GetOptions) (*core.PersistentVolumeClaim, error)
}

// Volumes reads only the volume named by a bound claim.
type Volumes interface {
	Get(context.Context, string, meta.GetOptions) (*core.PersistentVolume, error)
}

type Config struct {
	VolumeClaims       VolumeClaims
	Volumes            Volumes
	CheckReference     func(context.Context, admissioncontract.ClusterReference) error
	TaskResults        TaskResults
	Events             Events
	NodeConditions     NodeConditions
	PatchStore         *assistpatch.Checkpoints
	OffloadedNodes     OffloadedNodes
	PatchSecrets       func(context.Context, stateport.Run) ([][]byte, error)
	AssistSource       func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error)
	AssistChanges      func(context.Context, sourcecontract.Revision, string, int) (map[string]bool, error)
	InstanceID         string
	SecretStore        runtimeconfig.SecretDelivery
	Children           Children
	ChildRuns          ChildRuns
	PrepareChild       func(context.Context, admissioncontract.PreparedView, int64) (*admissioncontract.PreparedAdmission, error)
	Keeper             Keeper
	ObservationTimeout time.Duration
	Metrics            *Metrics
	Progress           ProgressStore
	Timing             TimingStore
	Reporter           Reporter
	HoldListeners      HoldListeners
	Logs               LogStore
	Archives           ArchiveStore
	Infrastructure     InfrastructureStore
	Workflows          Workflows
	Accounts           Accounts
	Pods               Pods
	Collection         NativeClients
	Runs               Runs
	Logger             *slog.Logger
	RateLimiter        workqueue.TypedRateLimiter[string]
	Cache              Cache
	Now                func() time.Time
}
type Executor struct {
	started          time.Time
	holdMu           sync.Mutex
	holdObservations map[holdPodKey]holdObservation
	resumeMu         sync.Mutex
	holdResumes      sync.Map
	patches          *assistpatch.Memory
	timings          *timingRegistry
	collector        *Executor
	live             *Executor
	storeConfigured  bool
	config           Config
	mu               sync.Mutex
	tracked          map[string]*tracking
	recoveryErrors   map[string]string
	childNotices     map[string]childNotice
	stopRefusals     sync.Map
	queue            workqueue.TypedRateLimitingInterface[string]
	captureReady     chan struct{}
	collectionReads  *rate.Limiter
	collectionWindow time.Time
	collectionCount  int
}

func New(c Config) *Executor {
	e := newExecutor(c)
	collection := e.config
	collection.RateLimiter = nil
	if c.Collection.Workflows != nil {
		collection.Workflows = c.Collection.Workflows
	}
	if c.Collection.Pods != nil {
		collection.Pods = c.Collection.Pods
	}
	e.collector = newExecutor(collection)
	e.timings = newTimings()
	e.collector.timings = e.timings
	if observations, ok := c.Cache.(interface {
		OnObservation(func(argowatch.NativeObservation))
	}); ok && c.Timing != nil {
		observations.OnObservation(e.timings.receive)
	}
	e.collector.live = e
	e.collector.patches = e.patches
	if c.Cache != nil {
		c.Cache.OnChange(e.changed)
	}
	return e
}

func newExecutor(c Config) *Executor {
	if c.Archives == nil {
		c.Archives, _ = c.Logs.(ArchiveStore)
	}
	if c.ObservationTimeout <= 0 {
		c.ObservationTimeout = 30 * time.Second
	}
	if c.Metrics == nil {
		c.Metrics = &Metrics{}
	}
	if c.Logger == nil {
		c.Logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if c.RateLimiter == nil {
		c.RateLimiter = workqueue.NewTypedItemExponentialFailureRateLimiter[string](time.Second, 8*time.Second)
	}
	e := &Executor{patches: assistpatch.NewMemory(), storeConfigured: c.SecretStore.Valid(), captureReady: make(chan struct{}, 1), config: c, tracked: make(map[string]*tracking), recoveryErrors: map[string]string{}, childNotices: map[string]childNotice{}, queue: workqueue.NewTypedRateLimitingQueue(c.RateLimiter)}
	if c.Now != nil {
		e.started = c.Now()
	}
	e.holdObservations = map[holdPodKey]holdObservation{}
	e.collectionReads = newCollectionReads()
	return e
}

// Shutdown releases the executor's queues, even when Run was never called.
// The owner must cancel and join Run before releasing the executor.
func (e *Executor) Shutdown() {
	e.queue.ShutDown()
	e.collector.queue.ShutDown()
}
