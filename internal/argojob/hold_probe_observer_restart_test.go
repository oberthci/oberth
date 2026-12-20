package argojob_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func probeDeadlineFailures() map[string]error {
	return map[string]error{
		"deadline":       context.DeadlineExceeded,
		"remoteDeadline": apierrors.NewInternalError(context.DeadlineExceeded),
		"transport":      errors.New("stream reset by peer"),
	}
}

func TestHoldProbeEndAfterObserverRestart(t *testing.T) {
	for _, observer := range []string{"warm", "restarted", "restarted with stale informer"} {
		for _, end := range []string{"expired", "resume", "release"} {
			for name := range probeDeadlineFailures() {
				t.Run(observer+"/"+end+"/"+name, func(t *testing.T) {
					checkProbeEndAfterObserverRestart(t, observer, end, name)
				})
			}
		}
	}
}

func checkProbeEndAfterObserverRestart(t *testing.T, observer, end, name string) {
	t.Helper()
	failure := probeDeadlineFailures()[name]
	f, e, logs, now := probeActionFixture(t)
	cache := f.config.Cache.(*fake.Cache)
	cache.PodObjects[0] = f.pods.Object.DeepCopy()
	if end == "expired" {
		setProbeTerminalReceipt(t, f, end)
	} else {
		recordProbeRaceAction(t, f, e, end)
	}
	if observer != "warm" {
		e.RVShutdownForTest()
		e = newTestExecutor(t, f.config)
	}
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		setResumeProbePodState(f.pods, "ended")
		if observer != "restarted with stale informer" {
			cache.PodObjects[0] = f.pods.Object.DeepCopy()
		}
		return failure
	}
	*now = now.Add(time.Second)
	logs.Reset()
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	want := "DEBUG"
	if name == "transport" {
		want = "ERROR"
	}
	checkProbeRaceLog(t, logs.String(), want)
	if !strings.Contains(logs.String(), failure.Error()) {
		t.Fatal("lost the probe cause", logs.String())
	}
}

func TestHoldProbeColdDeadlineRequiresEndEvidence(t *testing.T) {
	for _, state := range []string{"ended without evidence", "wrong receipt", "running", "replacement", "restart"} {
		t.Run(state, func(t *testing.T) {
			f, e, logs, now := probeActionFixture(t)
			cache := f.config.Cache.(*fake.Cache)
			cache.PodObjects[0] = f.pods.Object.DeepCopy()
			switch state {
			case "ended without evidence":
			case "wrong receipt":
				setProbeTerminalReceipt(t, f, "wrong Pod")
			default:
				recordProbeRaceAction(t, f, e, "resume")
			}
			if state == "restart" {
				// Discovery starts on the new main, so only the durable restart fence can reject the old intent.
				f.pods.Object.Status.ContainerStatuses[0].RestartCount++
				cache.PodObjects[0] = f.pods.Object.DeepCopy()
			}
			e.RVShutdownForTest()
			e = newTestExecutor(t, f.config)
			f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
				if state != "running" {
					setResumeProbePodState(f.pods, "ended")
				}
				if state == "replacement" {
					f.pods.Object.UID = "replacement"
				}
				return context.DeadlineExceeded
			}
			*now = now.Add(time.Second)
			logs.Reset()
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			checkProbeRaceLog(t, logs.String(), "ERROR")
		})
	}
}
