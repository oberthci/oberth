package argojob_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type pausePodSource interface {
	argojob.Pods
	List(context.Context, meta.ListOptions) (*core.PodList, error)
	Delete(context.Context, string, meta.DeleteOptions) error
}

type pausePodList struct {
	pausePodSource
	unavailable bool
}

func (p *pausePodList) List(ctx context.Context, o meta.ListOptions) (*core.PodList, error) {
	if p.unavailable {
		return nil, apierrors.NewServiceUnavailable("pod list temporarily unavailable")
	}
	return p.pausePodSource.List(ctx, o)
}

func TestHoldPauseSurvivesUnavailableEligibilityRead(t *testing.T) {
	for _, mode := range []string{"suspend conflict", "starting", "missing receipt"} {
		t.Run(mode, func(t *testing.T) { checkPauseAfterUnavailableRead(t, mode) })
	}
}

func checkPauseAfterUnavailableRead(t *testing.T, mode string) {
	t.Helper()
	f, _ := waitObservationFixture(t, mode)
	pods := &pausePodList{pausePodSource: f.config.Pods.(pausePodSource)}
	f.config.Pods = pods
	listener := &pauseListener{listened: true}
	f.config.HoldListeners = listener
	flows := f.config.Workflows.(*fake.Workflows)
	cache := f.config.Cache.(*fake.Cache)
	var notices []model.HeldNotice
	rep := f.config.Reporter.(*reportSpy)
	rep.HeldFunc = func(_ context.Context, h model.HeldNotice) error { notices = append(notices, h); return nil }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	observe := func() {
		cache.WorkflowObject = flows.Object.DeepCopy()
		e.ProcessForTest(t.Context(), flows.Object.Name)
	}
	if mode == "suspend conflict" {
		flows.BeforePatch = func() { flows.Object.ResourceVersion += "1" }
	}
	observe()
	wantWrites := map[string]int{"suspend conflict": 1, "missing receipt": 1}[mode]
	if listener.asks != 1 || len(notices) != 0 || flows.Patches != wantWrites {
		t.Fatal("did not capture attendance", listener.asks, len(notices), flows.Patches)
	}
	settleObservedHold(flows.Object, mode)
	flows.BeforePatch = nil
	listener.listened = false
	pods.unavailable = true
	observe()
	if len(notices) != 0 {
		t.Error("unavailable read spent the journal opening")
	}
	if ownsNativeHoldPause(flows.Object) != (mode == "missing receipt") {
		t.Error("unavailable read changed suspension")
	}
	pods.unavailable = false
	observe()
	if listener.asks != 1 || len(notices) != 1 || !notices[0].Actionable || !ownsNativeHoldPause(flows.Object) {
		t.Fatal("healthy read lost the native fence or actionable opening", listener.asks, notices, flows.Object.Annotations)
	}
}
