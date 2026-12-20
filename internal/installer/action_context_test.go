package installer

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/kube"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

// lateWatch delays the native watcher at its first look at the context, as a busy
// host does, until start closes.
type lateWatch struct {
	context.Context
	start, entered chan struct{}
	once           sync.Once
}

func newLateWatch(caller context.Context) *lateWatch {
	return &lateWatch{Context: caller, start: make(chan struct{}), entered: make(chan struct{})}
}

func (c *lateWatch) Done() <-chan struct{} {
	callers := make([]uintptr, 4)
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers)])
	for frame, more := frames.Next(); ; frame, more = frames.Next() {
		if strings.HasSuffix(frame.Function, "(*Upgrade).handleContext") {
			c.once.Do(func() { close(c.entered) })
			<-c.start
		}
		if !more {
			return c.Context.Done()
		}
	}
}

func actionHistory(t *testing.T, client kube.Interface) (*action.Configuration, ChartRequest) {
	t.Helper()
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "oberth", Version: "1.0.0", AppVersion: "v0.30.25", APIVersion: "v2"}}
	config := &action.Configuration{Releases: storage.Init(driver.NewMemory()), KubeClient: client, Capabilities: chartutil.DefaultCapabilities, Log: func(string, ...any) {}}
	first := &release.Release{Name: "oberth", Namespace: "oberth", Version: 1, Chart: ch, Info: &release.Info{Status: release.StatusDeployed}, Labels: revisionLabels(ChartRequest{Chart: ch})}
	if err := config.Releases.Create(first); err != nil {
		t.Fatal(err)
	}
	history, err := readHistory(t.Context(), config, "oberth")
	if err != nil {
		t.Fatal(err)
	}
	request := ChartRequest{Chart: ch, Namespace: "oberth", Values: map[string]any{}}
	request.bindHistory(history)
	return config, request
}

func revisionStatus(t *testing.T, config *action.Configuration) release.Status {
	t.Helper()
	last, err := config.Releases.Last("oberth")
	if err != nil || last.Version != 2 {
		t.Fatal("upgrade recorded no second revision", last, err)
	}
	return last.Info.Status
}

// The native watcher picks at random when it finds the action finished and the
// caller cancelled, so one round shows a wrong record only half of the time.
func TestFinishedUpgradeIgnoresLaterCancellation(t *testing.T) {
	var configs []*action.Configuration
	var late <-chan time.Time
	for range 32 {
		config, request := actionHistory(t, &kubefake.PrintingKubeClient{Out: io.Discard})
		caller, cancel := context.WithCancel(t.Context())
		watch := newLateWatch(caller)
		err := ChartLibrary{config: config}.upgrade(watch, config, request)
		cancel()
		close(watch.start)
		if err != nil {
			t.Fatal(err)
		}
		configs = append(configs, config)
		select {
		case <-watch.entered: // This watcher sees the caller and may still have to write.
			late = time.After(time.Second)
		default:
		}
	}
	if late != nil {
		<-late
	}
	for _, config := range configs {
		if status := revisionStatus(t, config); status != release.StatusDeployed {
			t.Fatal("finished upgrade was recorded again", status)
		}
	}
}

// Without this control, a renamed native watcher would empty the test above.
func TestLateWatchHoldsTheNativeWatcher(t *testing.T) {
	config, request := actionHistory(t, &kubefake.PrintingKubeClient{Out: io.Discard})
	watch := newLateWatch(t.Context())
	defer close(watch.start)
	if _, err := (ChartLibrary{config: config}).upgradeAction(config, request, false).RunWithContext(watch, "oberth", request.Chart, request.Values); err != nil {
		t.Fatal(err)
	}
	limit, cancel := testwait.Context(t)
	defer cancel()
	select {
	case <-watch.entered:
	case <-limit.Done():
		t.Fatal("the native upgrade no longer watches its context in handleContext")
	}
}

type heldUpdate struct {
	*kubefake.PrintingKubeClient
	entered, finish chan struct{}
}

func (c heldUpdate) Update(_, _ kube.ResourceList, _ bool) (*kube.Result, error) {
	close(c.entered)
	<-c.finish
	return &kube.Result{}, nil
}

func TestCancellationStillStopsARunningUpgrade(t *testing.T) {
	client := heldUpdate{&kubefake.PrintingKubeClient{Out: io.Discard}, make(chan struct{}), make(chan struct{})}
	defer close(client.finish)
	config, request := actionHistory(t, client)
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-client.entered
		cancel()
	}()
	if err := (ChartLibrary{config: config}).upgrade(caller, config, request); !errors.Is(err, context.Canceled) {
		t.Fatal("running upgrade ignored its caller", err)
	}
	if status := revisionStatus(t, config); status != release.StatusFailed {
		t.Fatal("cancelled upgrade was not recorded as failed", status)
	}
}

func TestActionContextKeepsTheCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		caller, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		running, stop := newActionContext(caller)
		defer stop()
		want, _ := caller.Deadline()
		if got, ok := running.Deadline(); !ok || !got.Equal(want) || running.Err() != nil {
			t.Fatal("running action lost its deadline", got, running.Err())
		}
		<-running.Done()
		if !errors.Is(running.Err(), context.DeadlineExceeded) {
			t.Fatal("running action hid its deadline", running.Err())
		}
	})
}
