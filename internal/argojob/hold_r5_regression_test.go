package argojob

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
)

func TestHoldArmingRejectsFractionalSeconds(t *testing.T) {
	leaf := wf.Template{Container: &core.Container{Command: []string{"true"}}}
	err := armHold(t.Context(), nativeLeaf{workflow: &wf.Workflow{}, template: &leaf}, nativebinding.Preparation{Assist: true, HoldTTL: time.Second + time.Nanosecond, HelperImage: "helper:1"}, admissioncontract.PlanEntry{HoldEligible: true})
	if err == nil {
		t.Fatal("arming accepts a TTL the seconds-only helper cannot represent")
	}
}

func TestHoldZeroTTLIsDefaultedBeforeValidation(t *testing.T) {
	p := nativebinding.Preparation{Assist: true, HelperImage: "helper:1"}
	if holdConfigured(p) {
		t.Fatal("zero TTL bypasses the common positive-seconds validator")
	}
	leaf := wf.Template{Container: &core.Container{Command: []string{"true"}}}
	if err := wrapHold(t.Context(), nativeLeaf{template: &leaf}, p); err != nil {
		t.Fatal("omitted TTL did not receive the default before validation", err)
	}
	for _, env := range leaf.Container.Env {
		if env.Name == "OBERTH_HOLD_TTL" && env.Value == "1800" {
			return
		}
	}
	t.Fatal("wrapper and helper disagree on the default TTL")
}

func TestHoldHasOnlyOnePauseCap(t *testing.T) {
	// The absolute first-failure cap always binds before a cumulative pause cap.
	// Keep the owner free of the unreachable second budget as well as testing expiry.
	if _, exists := reflect.TypeFor[holdOwner]().FieldByName("pausedFor"); exists {
		t.Fatal("hold owner retains an unreachable cumulative pause budget")
	}
	o, _, clock := testHoldOwner(t)
	clock.advance(time.Minute)
	o.waitLocked(true)
	clock.advance(4*time.Hour - time.Minute)
	if !o.expire() {
		t.Fatal("pause extended the cap beyond four hours from first failure")
	}
}

// A log keeps its lines, so only the clock line written at each clock change
// names a deadline; the failure line never repeats one that an open replaces.
func TestHoldFailureLogUsesEffectiveDeadline(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pause time.Duration
	}{
		{"paused", 10 * time.Minute},
		{"absolute cap", 3*time.Hour + 50*time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _, clock := testHoldOwner(t)
			o.waitLocked(true)
			clock.advance(tc.pause)
			o.waitLocked(false)
			request := fixRequest(1, "cycle")
			o.admit(t.Context(), request)
			<-o.dispatch
			o.completed <- holdCommandResult{request: request, code: 23}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			deadline := o.since.Add(min(20*time.Minute+tc.pause, 4*time.Hour))
			sink := &holdReadyWriter{ready: make(chan struct{})}
			ended := make(chan int, 1)
			go func() { ended <- o.loop(ctx, nil, sink) }()
			t.Cleanup(func() { cancel(); <-ended })
			if !awaitHoldDiagnostic(t, sink, "fix command failed") || !awaitHoldDiagnostic(t, sink, "held until") {
				t.Fatal("failed rerun did not log its hold and clock", holdDiagnosticText(sink))
			}
			got := holdDiagnosticText(sink)
			if !strings.Contains(got, "command exited 23; held for a fix: repair here and resume, or release") {
				t.Fatalf("failure line names a deadline: %q", got)
			}
			if want := deadline.UTC().Format("15:04"); strings.Count(got, "until ") != strings.Count(got, "held until "+want+" UTC") {
				t.Fatalf("hold clock ignores paused expiry or absolute cap: %q, want %s", got, want)
			}
		})
	}
}
