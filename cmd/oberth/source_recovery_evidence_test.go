package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/sourcedelivery"
)

func TestSourceDeliveryRecoveryRetainsKnownEvidence(t *testing.T) {
	f := newDeliveryFixtureWithArming(t, "source-recovery", true)
	caller := sourcedelivery.Caller{Namespace: f.w.Namespace, Workflow: f.w.Name, UID: string(f.w.UID), Pod: f.pod}
	_, _, err := f.o.beginSourceDelivery(t.Context(), caller)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.o.c.logs.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := runlog.Open(t.Context(), f.logDir, 4096)
	if err != nil {
		t.Fatal(err)
	}
	f.o.c.logs = restarted
	ctx, done, err := f.o.beginSourceDelivery(t.Context(), caller)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	result := runlog.InfrastructureReceipt{Kind: "source", StartedAt: f.o.c.clock.Now(), Delivered: true, AssistManifestKnown: true}
	if err := f.o.recordDelivery(ctx, caller, result); err != nil {
		t.Fatal(err)
	}
	done()
	receipts, err := restarted.Deliveries(t.Context(), f.run.ID)
	if err != nil || len(receipts) != 1 || !receipts[0].Delivered || !receipts[0].AssistManifestKnown || receipts[0].PodUID != string(f.pod.UID) {
		t.Fatal("replacement source delivery lost physical evidence", receipts, err)
	}
}
