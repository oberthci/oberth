package argojob_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
)

type shutdownChildBinding struct {
	argojob.Children
	stop  context.CancelFunc
	calls int
}

func (c *shutdownChildBinding) ChildBinding(context.Context, *wf.Workflow) (nativebinding.ChildBinding, bool, bool, error) {
	c.calls++
	c.stop()
	return nativebinding.ChildBinding{}, false, false, context.Canceled
}

func TestShutdownChildObservationLogging(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "shutdown"}[shutdown], func(t *testing.T) {
			f := newChildFixture(t)
			config := f.executorConfig()
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			trigger := func() {}
			if shutdown {
				trigger = stop
			}
			children := &shutdownChildBinding{Children: config.Children, stop: trigger}
			config.Children = children
			var output bytes.Buffer
			config.Logger = slog.New(slog.NewTextHandler(&output, nil))
			e := newTestExecutor(t, config)
			if shutdown {
				config.Cache.(*nativefake.Cache).Changed(f.child.Name)
				_ = e.Run(ctx)
			} else {
				e.ProcessForTest(ctx, f.child.Name)
				stop()
				_ = e.Run(ctx)
			}
			want := 1
			if shutdown {
				want = 0
			}
			if children.calls != 1 || strings.Count(output.String(), "level=ERROR") != want {
				t.Fatal("child observation lost shutdown scope", children.calls, output.String())
			}
		})
	}
}
