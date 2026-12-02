package app_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestConvertedReleaseAdmissionIsAtomicWithCompetingReleases(t *testing.T) {
	for _, kind := range []string{"same-tag-conversion", "lower-tag-receive"} {
		t.Run(kind, func(t *testing.T) { checkConcurrentConversion(t, kind) })
	}
}

type conversionBarrier struct {
	firstAtAccept, allowAccept, firstDone, arrived chan struct{}
}

func pauseConversion(f *fixture) conversionBarrier {
	b := conversionBarrier{make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}, 2)}
	slot := make(chan struct{}, 1)
	var attempts atomic.Int32
	f.d.ReleaseGate = func(ctx context.Context, _ string) (func(), error) {
		if attempts.Add(1) == 2 && len(slot) == 1 {
			b.arrived <- struct{}{}
		}
		select {
		case slot <- struct{}{}:
			return func() { <-slot }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.runs.BeforeAccept = func(ctx context.Context, batch stateport.BatchAcceptance) error {
		if batch.ReceiveID == "first" {
			close(b.firstAtAccept)
			select {
			case <-b.allowAccept:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	facts := f.d.ReleaseFacts
	f.d.ReleaseFacts = func(ctx context.Context, r app.Request, file string) (admissioncontract.ReleaseFacts, error) {
		value, err := facts(ctx, r, file)
		if r.RunID == "competitor" && err == nil {
			b.arrived <- struct{}{}
			select {
			case <-b.firstDone:
			case <-ctx.Done():
				return value, ctx.Err()
			}
		}
		return value, err
	}
	return b
}

func checkConcurrentConversion(t *testing.T, kind string) {
	t.Helper()
	f, r := conversionFixture(t, stepmodel.RunFailed, "v1.2.3-r10")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	b := pauseConversion(f)
	allow := sync.OnceFunc(func() { close(b.allowAccept) })
	finish := sync.OnceFunc(func() { close(b.firstDone) })
	defer allow()
	defer finish()
	s := f.new(t)
	first := startRequest("first", r)
	first.RerunOf = "old-ci"
	firstResult := make(chan error, 1)
	go func() { _, err := s.StartRun(ctx, first); firstResult <- err }()
	select {
	case <-b.firstAtAccept:
	case <-ctx.Done():
		t.Fatal("first conversion did not reach acceptance", ctx.Err())
	}
	secondResult := make(chan error, 1)
	go func() { secondResult <- f.competingRelease(ctx, s, r, kind) }()
	// With serialization the competitor reaches the occupied gate. Removing
	// serialization lets it verify stale facts instead. Neither path uses a sleep.
	select {
	case <-b.arrived:
	case <-ctx.Done():
		t.Fatal("competing admission did not arrive", ctx.Err())
	}
	allow()
	if err := <-firstResult; err != nil {
		t.Fatal("first conversion refused", err)
	}
	finish()
	if err := <-secondResult; err == nil {
		t.Fatal("competing release passed stale version facts")
	} else {
		expectRefusal(t, err, "release_old")
	}
	rows, err := f.runs.Runs(ctx, stateport.RunFilter{Repositories: []string{r.Repository}, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	releases := 0
	for _, row := range rows {
		if row.Release {
			releases++
		}
	}
	if releases != 1 || f.creates.Load() != 1 {
		t.Fatal("competing admissions created duplicate releases", releases, f.creates.Load())
	}
}

func (f *fixture) competingRelease(ctx context.Context, s *app.Submitter, r app.Request, kind string) error {
	if kind == "same-tag-conversion" {
		q := startRequest("competitor", r)
		q.RerunOf = "old-ci"
		_, err := s.StartRun(ctx, q)
		return err
	}
	// Receive holds the same repository gate around quarantine admission and
	// durable delivery; a lower version must see the conversion's accepted run.
	unlock, err := f.d.ReleaseGate(ctx, r.Repository)
	if err != nil {
		return err
	}
	defer unlock()
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		d.Release, d.ReleaseHead = true, r.ReleaseHead
		return d, nil
	}
	r.RunID, r.Ref.Name = "competitor", "refs/tags/v1.2.3-r2"
	push := app.Receive{ID: "competitor", Updates: []app.RefUpdate{{Request: r}}, Source: f.source, Forge: &tagForge{f: f, receive: "competitor"}}
	if _, err := s.Gate(ctx, push); err != nil {
		return err
	}
	_, err = s.Deliver(ctx, push)
	return err
}
