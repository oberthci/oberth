package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestShutdownWriterWaitPreservesProgressAndReplay(t *testing.T) {
	s := testStore(t)
	run, _ := accepted(t, s, "shutdown-progress")
	before := stateport.Progress{Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepRunning}}}
	next := stateport.Progress{Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepPassed}}}
	requireOK(t, s.SaveProgress(t.Context(), run.ID, before))
	run, err := s.Run(t.Context(), run.ID)
	requireOK(t, err)
	finish := stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: stepmodel.RunPassed}
	s.writes <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, err := range []error{s.SaveProgress(ctx, run.ID, next), s.Finish(ctx, stateport.Action{}, finish)} {
		if !errors.Is(err, context.Canceled) || publicerr.Classify(err).Reason() != "database writer is locked" {
			t.Fatal("writer wait lost shutdown cause", err)
		}
	}
	<-s.writes
	requireOK(t, s.Close())
	reopened, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, reopened.Close()) }()
	saved, err := reopened.Steps(t.Context(), run.ID)
	requireOK(t, err)
	current, err := reopened.Run(t.Context(), run.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(saved, before.Steps) || current.Status != run.Status || current.Revision != run.Revision {
		t.Fatal("cancelled writes changed committed facts", saved, current)
	}
	requireOK(t, reopened.SaveProgress(t.Context(), run.ID, next))
	requireOK(t, reopened.Finish(t.Context(), stateport.Action{}, finish))
	requireOK(t, reopened.Close())
	final, err := Open(t.Context(), s.path, s.options)
	requireOK(t, err)
	defer func() { requireOK(t, final.Close()) }()
	saved, err = final.Steps(t.Context(), run.ID)
	requireOK(t, err)
	current, err = final.Run(t.Context(), run.ID)
	requireOK(t, err)
	if !reflect.DeepEqual(saved, next.Steps) || current.Status != stepmodel.RunPassed || current.Revision != run.Revision+1 {
		t.Fatal("replay lost final progress or verdict", saved, current)
	}
}
