package app_test

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// conversionFixture records an old CI-only tag, then a fresh passing build of
// its commit. Its resolver supplies the server's newly verified release claim.
func conversionFixture(t *testing.T, status stepmodel.RunStatus) (*fixture, app.Request) {
	t.Helper()
	f := newFixture(t)
	s := f.new(t)
	r := releaseRequest()
	r.Ref.Name = "refs/tags/v1.2.3-r1"
	old := r
	old.Release, old.RunID = false, "old-ci"
	seedRun(t, f, s, old, status)
	build := request()
	build.RunID = "passed-build"
	seedRun(t, f, s, build, stepmodel.RunPassed)
	f.d.Resolver = fake.StartResolver{Resolve: func(_ context.Context, q service.StartRequest) (app.Request, error) {
		fresh := r
		fresh.RunID, fresh.Ref.Name = q.Request.ReceiveID, q.Request.Ref
		return fresh, nil
	}}
	f.d.ReleaseFacts = func(ctx context.Context, r app.Request, file string) (admissioncontract.ReleaseFacts, error) {
		return app.VerifiedReleaseFacts(ctx, r, file, f.runs)
	}
	return f, r
}

func seedRun(t *testing.T, f *fixture, s *app.Submitter, r app.Request, status stepmodel.RunStatus) {
	t.Helper()
	p, err := s.Admit(t.Context(), r, f.source)
	if err != nil {
		t.Fatal(err)
	}
	b := batch(p, r.RunID)
	if _, err := f.runs.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	row, err := f.runs.Run(t.Context(), r.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.runs.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: row.ID, Revision: row.Revision, Status: status}); err != nil {
		t.Fatal(err)
	}
}

func TestStartRunDeliversConvertedReleaseTagBeforeAcceptance(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, delivery := range []string{"absent", "identical", "conflict", "unavailable"} {
			t.Run(string(status)+"/"+delivery, func(t *testing.T) {
				f, r := conversionFixture(t, status)
				q := startRequest("converted", r)
				q.RerunOf = "old-ci"
				forge := &tagForge{f: f, receive: q.Request.ReceiveID}
				if delivery == "conflict" {
					forge.refuse = &gitport.AlreadyExistsError{Ref: r.Ref.Name}
				}
				f.d.DeliverTag = func(ctx context.Context, got app.Request) error {
					return forge.DeliverTag(ctx, got.Ref)
				}
				if delivery == "unavailable" {
					f.d.DeliverTag = nil
				}
				receipt, err := f.new(t).StartRun(t.Context(), q)
				want := delivery == "absent" || delivery == "identical"
				if (err == nil) != want || saved(f, q.Request.ReceiveID) != want {
					t.Fatal("tag delivery did not decide acceptance", receipt, err)
				}
				if !want {
					if f.creates.Load() != 0 {
						t.Fatal("refused tag delivery created native work")
					}
					return
				}
				if len(forge.delivered) != 1 || forge.delivered[0] != r.Ref || forge.runsAtThen[0] || forge.createsThen[0] != 0 {
					t.Fatal("exact tag was not delivered before acceptance", forge)
				}
				run, err := f.runs.Run(t.Context(), receipt.ID)
				if err != nil || !run.Release || run.Origin.RerunOf != q.RerunOf || f.creates.Load() != 1 {
					t.Fatal("conversion did not create one release", run, err)
				}
			})
		}
	}
}

func TestStartRunRefusedConversionDoesNotDeliverTag(t *testing.T) {
	f, r := conversionFixture(t, stepmodel.RunFailed)
	f.d.ReleaseFacts = func(context.Context, app.Request, string) (admissioncontract.ReleaseFacts, error) {
		return admissioncontract.ReleaseFacts{}, context.Canceled
	}
	forge := &tagForge{f: f, receive: "refused"}
	f.d.DeliverTag = func(ctx context.Context, r app.Request) error { return forge.DeliverTag(ctx, r.Ref) }
	_, err := f.new(t).StartRun(t.Context(), startRequest("refused", r))
	if err == nil || len(forge.delivered) != 0 || f.creates.Load() != 0 || saved(f, "refused") {
		t.Fatal("refused admission delivered a tag or created work", err)
	}
}
