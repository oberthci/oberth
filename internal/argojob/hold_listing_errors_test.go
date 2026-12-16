package argojob_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

type holdRunPort interface{ argojob.Runs }

type holdRunReadError struct {
	holdRunPort
	err error
}

func (r holdRunReadError) Run(context.Context, string) (stateport.Run, error) {
	return stateport.Run{}, r.err
}

func TestHoldListingReturnsInfrastructureErrors(t *testing.T) {
	for _, cause := range []error{errors.New("read failed"), publicerr.New(publicerr.Unavailable, "native read unavailable", "Retry the read.", nil), context.Canceled, context.DeadlineExceeded} {
		for _, source := range []string{"Pod", "run"} {
			t.Run(source+"/"+cause.Error(), func(t *testing.T) {
				f := liveResume(t)
				f.pods.ExecFunc = actionableTransport(f, 1)
				if source == "Pod" {
					f.pods.GetFunc = func() (*core.Pod, error) { return nil, cause }
				} else {
					f.config.Runs = holdRunReadError{holdRunPort: f.config.Runs, err: cause}
				}
				rows, err := newTestExecutor(t, f.config).Holds(t.Context(), f.request.Binding)
				if !errors.Is(err, cause) || len(rows) != 0 {
					t.Fatal("failed read became an empty successful list", rows, err)
				}
			})
		}
	}
}

func TestHoldListingReturnsHelperContextCancellation(t *testing.T) {
	f := liveResume(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		cancel()
		return ctx.Err()
	}
	if _, err := newTestExecutor(t, f.config).Holds(ctx, f.request.Binding); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled helper read became a successful list", err)
	}
}
