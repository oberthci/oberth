package app_test

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestConversionCannotOvertakePendingReleaseReceive(t *testing.T) {
	for _, kind := range []string{"recovered", "blocked"} {
		t.Run(kind, func(t *testing.T) {
			checkPendingReleaseConversion(t, kind == "recovered")
		})
	}
}

func checkPendingReleaseConversion(t *testing.T, recoverable bool) {
	t.Helper()
	f, higher := conversionFixture(t, stepmodel.RunFailed, "v1.2.3-r10")
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		d.Release, d.ReleaseHead = true, higher.ReleaseHead
		return d, nil
	}
	lower := higher
	lower.RunID, lower.Ref.Name = "pending-release", "refs/tags/v1.2.3-r2"
	push := app.Receive{ID: lower.RunID, Updates: []app.RefUpdate{{Request: lower}}, Source: f.source, Forge: &tagForge{f: f, receive: lower.RunID}}
	var s *app.Submitter
	// The receive adapter drains pending delivery before returning its gate.
	// The cache's actual recovery/fence is exercised by its owning tests.
	f.d.ReleaseGate = func(ctx context.Context, _ string) (func(), error) {
		_, err := s.Deliver(ctx, push)
		return func() {}, err
	}
	s = f.new(t)
	if _, err := s.Gate(t.Context(), push); err != nil {
		t.Fatal("lower release did not pass initial admission", err)
	}
	f.runs.BeforeAccept = func(context.Context, stateport.BatchAcceptance) error { return io.ErrClosedPipe }
	if _, err := s.Deliver(t.Context(), push); !errors.Is(err, io.ErrClosedPipe) || saved(f, push.ID) {
		t.Fatal("fixture did not retain an unaccepted release approval", err)
	}
	if recoverable {
		f.runs.BeforeAccept = nil
	}
	q := startRequest("converted", higher)
	q.RerunOf = "old-ci"
	_, err := s.StartRun(t.Context(), q)
	if !recoverable {
		if !errors.Is(err, io.ErrClosedPipe) || saved(f, q.Request.ReceiveID) || f.creates.Load() != 0 {
			t.Fatal("conversion bypassed pending receive failure", err)
		}
		return
	}
	if err != nil {
		t.Fatal("conversion after recovery refused", err)
	}
	f.assertRecoveredReleaseOrder(t, s, push, q.Request.ReceiveID)
}

func (f *fixture) assertRecoveredReleaseOrder(t *testing.T, s *app.Submitter, push app.Receive, converted string) {
	t.Helper()
	first, err := f.runs.Run(t.Context(), push.ID)
	if err != nil {
		t.Fatal("conversion overtook pending release", err)
	}
	second, err := f.runs.Run(t.Context(), converted)
	if err != nil || !first.Release || !second.Release || first.Sequence >= second.Sequence || f.creates.Load() != 2 {
		t.Fatal("pending receive and conversion were accepted out of order", first.Sequence, second.Sequence, err)
	}
	if _, err := s.Deliver(t.Context(), push); err != nil || f.creates.Load() != 2 {
		t.Fatal("pending receive replay created duplicate work", err)
	}
}
