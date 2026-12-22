package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/app/fake"
	"github.com/oberthci/oberth/internal/service"
)

func TestCreateFailureRerunActionRetainsManualPipeline(t *testing.T) {
	f, s, n := failedCreateFixture(t)
	r := receive()
	r.Source, r.Updates[0].Run, r.Updates[0].Request.File = f.source, true, ".oberth/walk.yaml"
	_, err := s.Gate(t.Context(), r)
	landedOK(t, err)
	_, err = s.Deliver(t.Context(), r)
	landedOK(t, err)
	landedOK(t, s.Close(t.Context()))
	resolver := f.d.Resolver
	f.d.Resolver = fake.StartResolver{Resolve: func(ctx context.Context, q service.StartRequest) (app.Request, error) {
		resolved, err := resolver.ResolveStart(ctx, q)
		if err != nil {
			return resolved, err
		}
		old, err := f.runs.Run(ctx, q.RerunOf)
		resolved.Original = &old
		resolved.RunID = q.Request.ReceiveID
		return resolved, err
	}}
	restarted, err := app.New(f.d)
	landedOK(t, err)
	defer restarted.Close(context.Background())
	first := startRequest("r2", request())
	first.RerunOf = "r1"
	out, err := restarted.StartRun(t.Context(), first)
	landedOK(t, err)
	if out.State != "failed" || out.Warning != "Rerun with oberth run rerun r2." {
		t.Fatal(out)
	}
	printedID := strings.TrimSuffix(strings.TrimPrefix(out.Warning, "Rerun with oberth run rerun "), ".")
	n.CreateError = nil
	next := startRequest("r3", request())
	next.RerunOf = printedID
	started, err := restarted.StartRun(t.Context(), next)
	landedOK(t, err)
	row, err := f.runs.Run(t.Context(), started.ID)
	landedOK(t, err)
	if started.State != "started" || row.Origin.RerunOf != printedID || row.Admission.SelectedFile != ".oberth/walk.yaml" || n.Posts != 3 {
		t.Fatal(started, row.Admission.SelectedFile, row.Origin, n.Posts)
	}
}
