package main

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/runlog"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestSourceRequestDatabaseDeadlineRecordsItsVerifiedPod(t *testing.T) {
	f := newDeliveryFixture(t)
	if err := f.o.c.store.Close(); err != nil {
		t.Fatal(err)
	}
	c := sourcedelivery.Config{Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 2, Transfers: 2, Auth: 1, WorkflowWaiters: 16}, Authenticate: f.authentication(t).Authenticate, Run: readRunAtDeadline(f), Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
		t.Error("failed run read reached source staging")
		return sourcedelivery.Staged{}, nil
	}, Now: f.o.c.clock.Now, RecordFailure: func(ctx context.Context, who sourcedelivery.Caller, started time.Time) error {
		return f.o.recordDelivery(ctx, who, runlog.InfrastructureReceipt{Kind: "source", StartedAt: started})
	}}
	body, err := json.Marshal(sourcedelivery.LoadRequest{Locator: f.run.ID, Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, "POST", sourcedelivery.LoadPath, strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+f.jwt)
		sourcedelivery.New(c).ServeHTTP(w, r)
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatal("source request never reached its deadline")
		}
	})
	if w.Code != 502 {
		t.Fatal("database failure was not unavailable", w.Code)
	}
	receipts, err := f.o.c.logs.Infrastructure(t.Context(), f.run.ID)
	if err != nil || len(receipts) != 1 || receipts[0].Kind != "source" || receipts[0].PodUID != string(f.pod.UID) {
		t.Fatal("terminal database delivery lost verified receipt", receipts, err)
	}
	f.assertDiagnosis(t, receipts)
}

func readRunAtDeadline(f deliveryFixture) func(context.Context, string) (sourcedelivery.Run, error) {
	return func(ctx context.Context, id string) (sourcedelivery.Run, error) {
		run, err := f.o.sourceRun(ctx, id)
		<-ctx.Done()
		return run, err
	}
}
