package runlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func sourceReceipt() InfrastructureReceipt {
	return InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", Step: "build", StartedAt: time.Unix(100, 0).UTC(), FinishedAt: time.Unix(101, 0).UTC(), Delivered: true}
}

func interruptedSource(t *testing.T, r InfrastructureReceipt) *Store {
	t.Helper()
	s := newStore(t, 4096)
	o := &archiveTestOwner{}
	s.BindArchiveOwner(o)
	_, _, err := s.BeginSourceDelivery(t.Context(), r)
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	t.Cleanup(func() { _ = restarted.Close() })
	restarted.BindArchiveOwner(o)
	return restarted
}

func TestSourceRecoverySettlesOnlyItsInterruptedIdentity(t *testing.T) {
	for _, change := range []string{"same", "workflow", "node", "path", "pod", "restart", "failure", "unregistered"} {
		t.Run(change, func(t *testing.T) {
			r := sourceReceipt()
			s := interruptedSource(t, r)
			switch change {
			case "workflow":
				r.WorkflowUID = "other"
			case "node":
				r.NodeID = "other"
			case "path":
				r.Step = "other"
			case "pod":
				r.PodUID = "other"
			case "restart":
				r.PodRestarts = 1
			case "failure":
				r.Delivered = false
			}
			registered, done, err := s.BeginSourceDelivery(t.Context(), r)
			requireArchiveOK(t, err)
			if _, err = s.Deliveries(t.Context(), "run"); err == nil {
				t.Fatal("opening a replacement request proved its result")
			}
			if change != "unregistered" {
				r = registered
			}
			requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
			done()
			_, err = s.Deliveries(t.Context(), "run")
			if (err == nil) != (change == "same") {
				t.Fatal("source recovery crossed an identity or result boundary", err)
			}
		})
	}
}

func TestSourceRecoveryReceiptSurvivesCrashBeforeCallbackJoin(t *testing.T) {
	r := sourceReceipt()
	s := interruptedSource(t, r)
	owner := s.owner
	registered, _, err := s.BeginSourceDelivery(t.Context(), r)
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), registered))
	if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
		t.Fatal("live source callback did not fence the archive")
	}
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(owner)
	got, err := restarted.Deliveries(t.Context(), "run")
	requireArchiveOK(t, err)
	if len(got) != 1 || got[0] != r {
		t.Fatal("synced success lost after callback process died", got)
	}
	requireArchiveOK(t, restarted.CompleteArchive(t.Context(), "run", "workflow", false))
}

func TestSourceRecoveryPreservesAnotherLiveCallbackAcrossCrash(t *testing.T) {
	r := sourceReceipt()
	s := interruptedSource(t, r)
	registered, _, err := s.BeginSourceDelivery(t.Context(), r)
	requireArchiveOK(t, err)
	_, _, err = s.BeginSourceDelivery(t.Context(), r)
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), registered))
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	if _, err := restarted.Deliveries(t.Context(), "run"); err == nil {
		t.Fatal("one success discharged another live callback")
	}
}

func TestSourceRecoveryDoesNotStrandAlreadyJoinedPredecessor(t *testing.T) {
	r := sourceReceipt()
	s, owner := archiveStore(t)
	_, firstDone, err := s.BeginSourceDelivery(t.Context(), r)
	requireArchiveOK(t, err)
	other := r
	other.PodUID = "other-pod"
	_, _, err = s.BeginSourceDelivery(t.Context(), other)
	requireArchiveOK(t, err)
	firstDone()
	registered, done, err := s.BeginSourceDelivery(t.Context(), r)
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), registered))
	done()
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(owner)
	registered, done, err = restarted.BeginSourceDelivery(t.Context(), other)
	requireArchiveOK(t, err)
	requireArchiveOK(t, restarted.RecordInfrastructure(t.Context(), registered))
	done()
	if _, err := restarted.Deliveries(t.Context(), "run"); err != nil {
		t.Fatal("an already-joined source predecessor stranded later recovery", err)
	}
	requireArchiveOK(t, restarted.CompleteArchive(t.Context(), "run", "workflow", false))
}

func TestSourceRecoveryCannotEraseUnidentifiedReleasedCallback(t *testing.T) {
	s := newStore(t, 4096)
	// Released indexes record an anonymous pending count. No identity may be
	// guessed for that callback, including when a source later succeeds.
	body := `{"run_id":"run","size":0,"reason":"","containers":[],"generation":1,"pending_deliveries":1}`
	requireArchiveOK(t, os.WriteFile(s.directory+"/run.index.json", []byte(body), 0600))
	r, done, err := s.BeginSourceDelivery(t.Context(), sourceReceipt())
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	done()
	if _, err = s.Deliveries(t.Context(), "run"); err == nil {
		t.Fatal("source success invented a released callback identity")
	}
}

func TestSourceRecoverySyncFailureCannotDischargeInterruption(t *testing.T) {
	s := interruptedSource(t, sourceReceipt())
	r, done, err := s.BeginSourceDelivery(t.Context(), sourceReceipt())
	requireArchiveOK(t, err)
	s.archiveFault = func(point string) error {
		if point == "index.before-rename" {
			return errors.New("test write refused")
		}
		return nil
	}
	if err := s.RecordInfrastructure(t.Context(), r); err == nil {
		t.Fatal("test did not refuse the receipt write")
	}
	done()
	s.archiveFault = nil
	if _, err := s.Deliveries(t.Context(), "run"); err == nil {
		t.Fatal("failed receipt write proved a recovered delivery")
	}
}

func TestSourceRegistrationBoundsAndIdentityValidation(t *testing.T) {
	s := newStore(t, 4096)
	r := sourceReceipt()
	r.PodUID = ""
	if _, _, err := s.BeginSourceDelivery(t.Context(), r); err == nil {
		t.Fatal("registered an unverified physical identity")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.BeginSourceDelivery(ctx, sourceReceipt()); err == nil {
		t.Fatal("registered after cancellation")
	}
	s.deliveries["run"] = &deliveryFlight{sources: map[string]bool{}}
	for i := 0; i < maxVolatileDeliveryReceipts; i++ {
		s.deliveries["run"].sources[strings.Repeat("a", i+1)] = true
	}
	if _, _, err := s.BeginSourceDelivery(t.Context(), sourceReceipt()); err == nil {
		t.Fatal("source callback memory grew beyond its bound")
	}
	data, err := json.Marshal(index{RunID: "run", PendingDeliveries: 0, PendingSources: []pendingSource{{Token: "callback", InfrastructureReceipt: sourceReceipt()}}})
	requireArchiveOK(t, err)
	if _, err := decodeIndex(data, "run"); err == nil {
		t.Fatal("index accepted more source identities than pending deliveries")
	}
}
