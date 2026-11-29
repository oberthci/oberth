package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/oberthci/oberth/internal/publicerr"
	ports "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPurgePreparationPrecedesDurableIntent(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunFailed)
	failure := errors.New("archive completion unknown")
	f.c.Logs = ports.LogsFuncs{PreparePurgeFunc: func(context.Context, stateport.Run, stateport.Action) error { return failure }, PurgeFunc: func(context.Context, stateport.Run) error { t.Fatal("unprepared removal"); return nil }}
	f.restart(t)
	_, err := f.s.Purge(t.Context(), admin(), actionInput{ID: runID, What: "logs", Reason: "space"})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	_, err = f.store.PurgeReceipt(t.Context(), runID)
	requireCode(t, err, publicerr.NotFound)
}

func TestPurgeCompletedRepeatDoesNotRemoveAgain(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunFailed)
	removed := 0
	f.logs.PurgeFunc = func(context.Context, stateport.Run) error { removed++; return nil }
	q := actionInput{ID: runID, What: "logs", Reason: "space"}
	if _, err := f.s.Purge(t.Context(), admin(), q); err != nil {
		t.Fatal(err)
	}
	f.c.Logs = ports.LogsFuncs{PreparePurgeFunc: func(context.Context, stateport.Run, stateport.Action) error {
		t.Fatal("completed purge was prepared again")
		return nil
	}}
	f.restart(t)
	if _, err := f.s.Purge(t.Context(), admin(), q); err != nil || removed != 1 {
		t.Fatal("completed repeat removed bytes again", removed, err)
	}
}

func TestPurgePreparationOwnsDurableIntent(t *testing.T) {
	f := setup(t)
	f.seed(stepmodel.RunFailed)
	f.logs.PurgeFunc = func(ctx context.Context, r stateport.Run) error {
		receipt, err := f.store.PurgeReceipt(ctx, r.ID)
		if err != nil || receipt.ID != "logs:"+r.ID || receipt.Completed {
			t.Fatal("preparation did not establish pending intent", receipt, err)
		}
		if calls := f.store.Calls()["BeginPurge"]; calls != 1 {
			t.Fatal("service repeated the preparation's durable begin", calls)
		}
		return nil
	}
	if _, err := f.s.Purge(t.Context(), admin(), actionInput{ID: runID, What: "logs", Reason: "space"}); err != nil {
		t.Fatal(err)
	}
}
