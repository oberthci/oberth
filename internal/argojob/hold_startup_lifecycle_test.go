package argojob_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	kexec "k8s.io/client-go/util/exec"
)

func TestNewContainerPassiveHoldWaitsForCompletedProbe(t *testing.T) {
	for _, reply := range []string{"held", "failed", "negative"} {
		t.Run(reply, func(t *testing.T) {
			checkNewContainerPassiveProbe(t, reply)
		})
	}
}

func checkNewContainerPassiveProbe(t *testing.T, reply string) {
	t.Helper()
	f := liveResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	e := newTestExecutor(t, f.config)
	now = now.Add(time.Second)
	main := &f.pods.Object.Status.ContainerStatuses[0]
	main.Ready, main.State.Running.StartedAt = false, meta.NewTime(now)
	transport := f.pods.ExecFunc
	calls := 0
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		calls++
		switch reply {
		case "failed":
			return errors.New("status transport unavailable")
		case "negative":
			return kexec.CodeExitError{Code: 122}
		default:
			return transport(ctx, q)
		}
	}
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err := e.LiveHolds(t.Context(), r)
	if err != nil || len(rows) != 0 || calls != 0 {
		t.Fatal("new container was listed before its first probe", rows, err, calls)
	}
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	rows, err = e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if calls == 0 {
		t.Fatal("passive filter hid the candidate from discovery")
	}
	if reply == "negative" {
		if len(rows) != 0 {
			t.Fatal("negative probe left a hold row", rows)
		}
	} else if len(rows) != 1 || rows[0].AvailabilityUnknown != (reply == "failed") {
		t.Fatal("completed first probe did not decide visibility", rows)
	}
}

func TestPassiveHoldKeepsUnprovenContainerStart(t *testing.T) {
	for _, age := range []string{"missing", "equal", "earlier", "ready"} {
		t.Run(age, func(t *testing.T) {
			f := liveResume(t)
			e := newTestExecutor(t, f.config)
			main := &f.pods.Object.Status.ContainerStatuses[0]
			main.Ready = age == "ready"
			switch age {
			case "equal":
				main.State.Running.StartedAt = meta.NewTime(compositionClock())
			case "earlier":
				main.State.Running.StartedAt = meta.NewTime(compositionClock().Add(-time.Second))
			case "ready":
				main.State.Running.StartedAt = meta.NewTime(compositionClock().Add(time.Second))
			}
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			rows, err := e.LiveHolds(t.Context(), r)
			if err != nil || len(rows) != 1 || !rows[0].AvailabilityUnknown {
				t.Fatal("unproven startup hid a possible hold", rows, err)
			}
		})
	}
}
