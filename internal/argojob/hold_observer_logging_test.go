package argojob_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestReviewObserverPreservesTransportCause(t *testing.T) {
	f := liveResume(t)
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cause := errors.New("review-marker: stream reset by peer")
	f.pods.ExecFunc = func(context.Context, argojob.ExecRequest) error {
		cancel()
		return cause
	}
	_ = newTestExecutor(t, f.config).Run(ctx)
	if !strings.Contains(logs.String(), cause.Error()) {
		t.Fatalf("observer hid transport cause: %s", logs.String())
	}
}
