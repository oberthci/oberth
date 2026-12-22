package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Go through admission with a real Workflow deadline before observing the hold.
func nativeDeadlineResume(t *testing.T) *liveResumeFixture {
	t.Helper()
	f := liveResumeKind(t, "review-inline-dag-deadline-script")
	w := f.config.Workflows.(*fake.Workflows).Object
	w.Status.StartedAt = meta.NewTime(compositionClock().Add(-40 * time.Second))
	f.pods.Object.Status.StartTime = new(meta.NewTime(compositionClock().Add(-20 * time.Second)))
	f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(30))
	return f
}

func TestHoldNativeDeadlineTooShort(t *testing.T) {
	for _, kind := range []string{"workflow", "pod", "subsecond", "rerun"} {
		t.Run(kind, func(t *testing.T) {
			f := nativeDeadlineResume(t)
			w := f.config.Workflows.(*fake.Workflows).Object
			switch kind {
			case "workflow":
				w.Status.StartedAt.Time = compositionClock().Add(-59 * time.Second)
			case "pod":
				f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(21))
			case "subsecond":
				f.pods.Object.Status.StartTime.Time = compositionClock().Add(-30*time.Second + 999*time.Millisecond)
			case "rerun":
				n := w.Status.Nodes[f.request.Hold.NodeID]
				n.StartedAt.Time = f.request.Hold.HeldSince.Add(-10 * time.Second)
				w.Status.Nodes[n.ID] = n
			}
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "native deadline too soon")
			if h.RemainingMS <= 0 {
				t.Fatal("short deadline was treated as expired", h)
			}
			assertDeadlineResumeRefusal(t, f, e, "native deadline too soon")
		})
	}
}

func TestHoldNativeDeadlineExpired(t *testing.T) {
	for _, kind := range []string{"workflow", "pod", "hold TTL"} {
		t.Run(kind, func(t *testing.T) {
			f := nativeDeadlineResume(t)
			switch kind {
			case "workflow":
				f.config.Workflows.(*fake.Workflows).Object.Status.StartedAt.Time = compositionClock().Add(-60 * time.Second)
			case "pod":
				f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(20))
			case "hold TTL":
				f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
					_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
					return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 1, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 0})
				}
			}
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "hold expired")
			if h.RemainingMS != 0 {
				t.Fatal("expired hold showed remaining time", h)
			}
			assertDeadlineResumeRefusal(t, f, e, "hold expired")
		})
	}
}

func TestHoldNativeDeadlineBecomesTooShortBeforeDispatch(t *testing.T) {
	f := nativeDeadlineResume(t)
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	f.before = func(context.Context) error { now = now.Add(9 * time.Second); return nil }
	err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	if err == nil || publicerr.Classify(err).Reason() != "native deadline too soon" {
		t.Fatal("short native deadline was not rechecked before dispatch", err)
	}
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if f.writes != 1 || f.dispatches != 0 || r.Assistance.Count != 0 {
		t.Fatal("deadline passing during acceptance counted a fix", f.writes, f.dispatches, r.Assistance)
	}
}

func assertDeadlineResumeRefusal(t *testing.T, f *liveResumeFixture, e *argojob.Executor, reason string) {
	t.Helper()
	err := e.HoldResume(t.Context(), f.request)
	if err == nil {
		t.Fatal("deadline allowed resume")
	}
	p := publicerr.Classify(err)
	remedy := model.HoldAbandonRemedy
	if reason == "native deadline too soon" {
		remedy = "Release hold; increase run or step deadline before a new push; assist TTL cannot extend it."
		// One sentence about this hold: time left in seconds or minutes, then the fix path.
		if !strings.HasPrefix(p.Detail, "Only ") || !strings.HasSuffix(p.Detail, " remain before the native deadline; push the fix in a commit, with a longer activeDeadlineSeconds if needed.") || strings.Contains(p.Detail, " ms ") {
			t.Fatal("short deadline detail is not about this hold", p.Detail)
		}
		compositionOK(t, publicerr.CheckMessage(p.Detail, 120))
	}
	if p.Code() != publicerr.InvalidTransition || p.Reason() != reason || p.Remedy() != remedy {
		t.Fatal("deadline lost its typed refusal", p)
	}
	compositionOK(t, publicerr.CheckMessage(p.Reason(), 40))

	if f.writes != 0 || f.dispatches != 0 || f.pods.Deletes != 0 {
		t.Fatal("refused deadline recorded or dispatched a fix", f.writes, f.dispatches, f.pods.Deletes)
	}
}

func TestHoldNativeDeadlineCapsTTL(t *testing.T) {
	for _, kind := range []string{"workflow", "pod", "hold", "minimum"} {
		t.Run(kind, func(t *testing.T) {
			f := nativeDeadlineResume(t)
			w := f.config.Workflows.(*fake.Workflows).Object
			want := int64(10000)
			switch kind {
			case "workflow":
				w.Status.StartedAt.Time = compositionClock().Add(-55 * time.Second)
				want = 5000
			case "hold":
				w.Status.StartedAt.Time = compositionClock()
				f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(120))
				want = 60000
			case "minimum":
				f.pods.Object.Spec.ActiveDeadlineSeconds = new(int64(22))
				want = 2000
			}
			workflow, pod := w.DeepCopy(), f.pods.Object.DeepCopy()
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "")
			if h.RemainingMS != want || kind != "hold" && h.ClockReason != "native deadline" {
				t.Fatal("TTL exceeded the earliest deadline", h, want)
			}
			compositionOK(t, e.HoldResume(t.Context(), f.request))
			if f.dispatches != 1 || !reflect.DeepEqual(workflow, w) || !reflect.DeepEqual(pod, f.pods.Object) {
				t.Fatal("resume changed the native attempt or its deadline")
			}
		})
	}
}
