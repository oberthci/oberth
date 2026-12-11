package argojob_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

type asynchronousUpstreamPods struct {
	*fake.Pods
	deletedAt time.Time
	delay     time.Duration
}

func (p *asynchronousUpstreamPods) Delete(context.Context, string, meta.DeleteOptions) error {
	p.Deletes++
	p.deletedAt = (clock.RealClock{}).Now()
	return nil
}
func (p *asynchronousUpstreamPods) List(ctx context.Context, o meta.ListOptions) (*core.PodList, error) {
	if !p.deletedAt.IsZero() && (clock.RealClock{}).Since(p.deletedAt) >= p.delay {
		p.Object = nil
	}
	return p.Pods.List(ctx, o)
}

func TestFromStepSingleCallWaitsForPods(t *testing.T) {
	f := upstreamResumeFixture(t)
	p := &asynchronousUpstreamPods{Pods: f.pods, delay: 3 * time.Second}
	f.config.Pods = p
	e := argojob.New(f.config)
	synctest.Test(t, func(t *testing.T) {
		if err := e.HoldResume(t.Context(), f.request); err != nil {
			t.Fatal("first call did not finish accepted retry", err)
		}
		w := f.config.Workflows.(*fake.Workflows).Object
		if p.Object != nil || w.Spec.Suspend != nil && *w.Spec.Suspend {
			t.Fatal("retry released before old Pod disappeared")
		}
		checkFromResumeCounts(t, f)
	})
}

func TestFromStepPodWaitBoundAndCancellation(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		t.Run(map[bool]string{false: "bound", true: "cancel"}[cancelEarly], func(t *testing.T) {
			f := upstreamResumeFixture(t)
			p := &asynchronousUpstreamPods{Pods: f.pods, delay: time.Hour}
			f.config.Pods = p
			e := argojob.New(f.config)
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if cancelEarly {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, time.Second)
					defer cancel()
				}
				started := (clock.RealClock{}).Now()
				if err := e.HoldResume(ctx, f.request); err == nil {
					t.Fatal("pending deletion reported success")
				}
				elapsed := (clock.RealClock{}).Since(started)
				if elapsed == 0 || elapsed > 5*time.Second || cancelEarly && elapsed != time.Second {
					t.Fatal("cleanup did not honor wait bound", elapsed)
				}
				w := f.config.Workflows.(*fake.Workflows).Object
				if w.Spec.Suspend == nil || !*w.Spec.Suspend || p.Deletes != 1 {
					t.Fatal("pending deletion lost native fence")
				}
			})
		})
	}
}
