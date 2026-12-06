package service_test

import (
	"context"
	"errors"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type viewReads struct {
	service.RunStore
	lookups int
}

func (r *viewReads) LookupRun(ctx context.Context, scope []string, id string) (stateport.Run, error) {
	r.lookups++
	return r.RunStore.LookupRun(ctx, scope, id)
}

func (*viewReads) Run(context.Context, string) (stateport.Run, error) {
	return stateport.Run{}, errors.New("view requested the complete admission")
}

func (*viewReads) ResolveRun(context.Context, []string, string) (stateport.Run, error) {
	return stateport.Run{}, errors.New("view requested the complete admission")
}

func TestRunGetSelectsMetadataWithoutAdmission(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	reads := &viewReads{RunStore: f.store}
	f.c.Runs = reads
	f.restart(t)
	for _, q := range []apicontract.RunGetArgs{
		{ID: r.ID}, {ID: r.ID[:8]},
	} {
		before := reads.lookups
		call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), q)
		got, err := execute(t.Context(), call, err)
		if err != nil || got.ID != r.ID || len(got.Steps) != 2 || reads.lookups != before+2 {
			t.Fatal("run_get did not refresh its metadata selection", q, got, err, reads.lookups)
		}
	}
}

func TestHoldListSelectsMetadataWithoutAdmission(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	reads := &viewReads{RunStore: f.store}
	f.c.Runs = reads
	f.restart(t)
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: r.ID})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.Holds) != 0 || reads.lookups != 1 {
		t.Fatal("hold list decoded the complete admission", got, err, reads.lookups)
	}
}

type holdReads struct {
	service.RunStore
	full, resolutions int
}

func (r *holdReads) Run(ctx context.Context, id string) (stateport.Run, error) {
	r.full++
	return r.RunStore.Run(ctx, id)
}

func (r *holdReads) ResolveRun(ctx context.Context, scope []string, id string) (stateport.Run, error) {
	r.resolutions++
	return r.RunStore.ResolveRun(ctx, scope, id)
}

func TestLiveHoldListSuppliesAdmissionWithoutFallbackRead(t *testing.T) {
	t.Parallel()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.RunID = r.ID
	r.Admission.Workflow = &wf.Workflow{}
	f.store.native.SeedRun(r)
	reads := &holdReads{RunStore: f.store}
	f.c.Runs = reads
	listed := 0
	f.holds.Listing = func(ctx context.Context, r stateport.Run) ([]model.LiveHold, error) {
		// Model the native reader's fallback: a light projection needs another Run.
		if r.Admission.RunID == "" {
			var err error
			r, err = reads.Run(ctx, r.ID)
			if err != nil {
				return nil, err
			}
		}
		listed++
		if r.Admission.RunID == "" || r.Admission.Workflow == nil {
			t.Fatal("live hold did not receive its sealed admission")
		}
		return []model.LiveHold{fixtureHold(r.ID)}, nil
	}
	f.restart(t)
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	if reads.resolutions != 1 || reads.full != 0 {
		t.Fatal("active assisted preparation skipped scoped admission", reads.resolutions, reads.full)
	}
	got, err := call(t.Context())
	if err != nil || len(got.Holds) != 1 || listed != 1 || reads.full != 0 {
		t.Fatal("live hold required a second full read", got, err, listed, reads.full)
	}
}

func TestTerminalAssistedHoldListSelectsMetadata(t *testing.T) {
	t.Parallel()
	f := setup(t)
	r := f.seed(stepmodel.RunPassed)
	r.Origin.AssistRequested = true
	f.store.native.SeedRun(r)
	reads := &viewReads{RunStore: f.store}
	f.c.Runs = reads
	f.restart(t)
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: r.ID})
	_, err = execute(t.Context(), call, err)
	if err != nil || reads.lookups != 1 {
		t.Fatal("terminal assisted read loaded admission", err, reads.lookups)
	}
}
