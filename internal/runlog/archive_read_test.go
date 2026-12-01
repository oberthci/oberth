package runlog

import (
	"encoding/json"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestArchiveReadRoutingRetriesTransferRace(t *testing.T) {
	s, o := archiveStore(t)
	r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source"}
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	started, release := make(chan struct{}), make(chan struct{})
	var blocked atomic.Bool
	o.readState = func(old logcontract.ArchiveState) logcontract.ArchiveState {
		if blocked.CompareAndSwap(false, true) {
			close(started)
			<-release
		}
		return old
	}
	done := make(chan error, 1)
	go func() {
		got, err := s.Infrastructure(t.Context(), "run")
		if err == nil && len(got) != 1 {
			err = archiveUnavailable()
		}
		done <- err
	}()
	<-started
	requireArchiveOK(t, s.sealArchive(t.Context(), "run"))
	o.state.Receipt, o.state.Snapshot = "fence", &p.Snapshot
	_, err = s.Purge(t.Context(), "run")
	requireArchiveOK(t, err)
	close(release)
	requireArchiveOK(t, <-done)
}

func TestArchiveTransferredReceiptValidation(t *testing.T) {
	s, o := archiveStore(t)
	o.state.Receipt = "fence"
	o.state.Snapshot = &logcontract.ArchiveSnapshot{Infrastructure: json.RawMessage("[{}]")}
	if _, err := s.Infrastructure(t.Context(), "run"); err == nil {
		t.Fatal("invalid SQL receipt became certain history")
	}
}

func TestArchiveCompletionSealKeepsStableReadsAvailable(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained")))
	requireArchiveOK(t, s.sealArchive(t.Context(), "run"))
	got, _, err := s.Read(t.Context(), "run", ReadRequest{})
	requireArchiveOK(t, err)
	if string(got) != "retained" {
		t.Fatal("completion seal lost stable bytes", string(got))
	}
	requireArchiveOK(t, s.lock(t.Context()))
	s.seal.transfer = true
	s.unlock()
	if _, _, err := s.Read(t.Context(), "run", ReadRequest{}); err == nil {
		t.Fatal("transfer seal admitted a new byte read")
	}
}

func TestArchiveStaleAbsenceCannotReleaseNewSeal(t *testing.T) {
	s, o := archiveStore(t)
	started, release := make(chan struct{}), make(chan struct{})
	o.readState = func(old logcontract.ArchiveState) logcontract.ArchiveState { close(started); <-release; return old }
	done := make(chan error, 1)
	go func() { _, err := s.ArchiveReady(t.Context(), "run", "workflow"); done <- err }()
	<-started
	requireArchiveOK(t, s.sealArchive(t.Context(), "run"))
	close(release)
	requireArchiveOK(t, <-done)
	if s.seal == nil {
		t.Fatal("lookup from before the phase released its new seal")
	}
}

func TestDeliveriesRetainSuccessfulPodIdentitiesAcrossTransfer(t *testing.T) {
	s, o := archiveStore(t)
	receipts := []InfrastructureReceipt{{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "first", Kind: "source", Delivered: true}, {RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "replacement", Kind: "source", Delivered: true}}
	for _, r := range receipts {
		requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	}
	assert := func() {
		t.Helper()
		got, err := s.Deliveries(t.Context(), "run")
		requireArchiveOK(t, err)
		if !reflect.DeepEqual(got, receipts) {
			t.Fatal("complete physical Pod history was lost", got)
		}
		got[0].PodUID = "caller-mutation"
		got, err = s.Deliveries(t.Context(), "run")
		requireArchiveOK(t, err)
		if !reflect.DeepEqual(got, receipts) {
			t.Fatal("caller changed physical Pod history", got)
		}
		failures, err := s.Infrastructure(t.Context(), "run")
		requireArchiveOK(t, err)
		if len(failures) != 0 {
			t.Fatal("successful delivery became infrastructure failure", failures)
		}
	}
	assert()
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	_, err = p.Resolve(t.Context())
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.sealArchive(t.Context(), "run"))
	o.state.Receipt, o.state.Snapshot = "fence", &p.Snapshot
	_, err = s.Purge(t.Context(), "run")
	requireArchiveOK(t, err)
	assert()
}
