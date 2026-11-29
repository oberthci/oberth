package runlog

import (
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/logcontract"
	"reflect"
	"testing"
	"time"
)

func TestArchiveSealRefusesEveryWriterWithoutHealthMutation(t *testing.T) {
	s, _ := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("old")))
	before, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	requireArchiveOK(t, s.sealArchive(t.Context(), "run"))
	entry := native("node")
	r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", FinishedAt: time.Unix(100, 0)}
	writers := []func() error{
		func() error { return s.Append(t.Context(), "run", []byte("late")) },
		func() error { return s.Track(t.Context(), "run", []ContainerLog{entry}) },
		func() error { _, err := s.Reserve(t.Context(), "run", entry); return err },
		func() error { _, err := s.ReserveFinal(t.Context(), "run", entry); return err },
		func() error { return s.RecordInfrastructure(t.Context(), r) },
		func() error { return s.RecordGap(t.Context(), "run", entry, Gap{Reason: PodMissing}) },
	}
	for i, write := range writers {
		if err := write(); err == nil {
			t.Fatal("sealed writer admitted", i)
		}
	}
	after, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	if !reflect.DeepEqual(before, after) || s.infrastructureHealth.count != 0 {
		t.Fatal("seal refusal changed durable index or volatile health")
	}
}

func TestArchiveAdmissionCacheEvictionRetainsDurableFence(t *testing.T) {
	s, o := archiveStore(t)
	for i := range maxArchiveAdmissions + 1 {
		requireArchiveOK(t, s.lockWrite(t.Context(), fmt.Sprint("run-", i)))
		s.unlock()
	}
	if len(s.admitted) != maxArchiveAdmissions {
		t.Fatal("admission cache is unbounded", len(s.admitted))
	}
	delete(s.admitted, "run-0")
	o.state.Receipt = "retained-fence"
	if err := s.Append(t.Context(), "run-0", []byte("late")); err == nil {
		t.Fatal("cache eviction forgot SQL fence")
	}
}

func TestArchiveHandoffResolvesLostCommitReply(t *testing.T) {
	s, o := archiveStore(t)
	o.commitErr = fmt.Errorf("lost SQL reply")
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", true))
	ready, err := s.ArchiveReady(t.Context(), "run", "workflow")
	requireArchiveOK(t, err)
	if !ready {
		t.Fatal("committed handoff lost with reply")
	}
}

func TestArchiveHandoffUncertaintyIsNeverForgotten(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", nil))
	s.infrastructureHealth.markUncertain("run")
	if err := s.CompleteArchive(t.Context(), "run", "workflow", true); err == nil || o.state.Handoff != nil {
		t.Fatal("overflow uncertainty became archive completion", err)
	}
	for i := range maxUncertainDeliveryRuns {
		s.infrastructureHealth.markUncertain(fmt.Sprint("unknown-", i))
	}
	if _, err := s.infrastructureHealth.full("run", nil); err == nil {
		t.Fatal("uncertainty bound forgot older unknown run")
	}
}

func TestArchiveHandoffResolvesUnavailableCommitOutcomeOnRetry(t *testing.T) {
	for _, absent := range []bool{false, true} {
		t.Run(fmt.Sprint("absent-", absent), func(t *testing.T) {
			s, o := archiveStore(t)
			requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained")))
			generation := o.state.Generation
			o.commitAbsent, o.hideStateAfterCommit, o.commitErr = absent, true, fmt.Errorf("lost commit reply")
			if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
				t.Fatal("unavailable SQL outcome was guessed")
			}
			if err := s.Append(t.Context(), "run", []byte("late")); err == nil {
				t.Fatal("uncertain outcome unsealed target")
			}
			o.stateHidden, o.hideStateAfterCommit, o.commitAbsent, o.commitErr = false, false, false, nil
			requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
			if o.state.Handoff == nil || o.state.Generation < generation || !absent && o.state.Generation != generation {
				t.Fatal("retry lost the committed generation or moved backwards", o.state)
			}
		})
	}
}

func TestArchiveTransferRequiresEveryDurableSnapshotField(t *testing.T) {
	s, o := archiveStore(t)
	r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source"}
	requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
	p, err := s.PrepareArchive(t.Context(), "run")
	requireArchiveOK(t, err)
	o.state.Receipt = "fence"
	o.state.Snapshot = &logcontract.ArchiveSnapshot{Proof: p.Snapshot.Proof, Infrastructure: json.RawMessage("[]")}
	if _, err := p.Resolve(t.Context()); err == nil {
		t.Fatal("partial transfer retired its seal")
	}
	o.state.Snapshot = &p.Snapshot
	confirmed, err := p.Resolve(t.Context())
	requireArchiveOK(t, err)
	if !confirmed {
		t.Fatal("complete snapshot was not confirmed")
	}
}

func TestArchiveConfirmedAbsentHandoffReleasesCompletionSeal(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("retained")))
	o.commitAbsent, o.hideStateAfterCommit, o.commitErr = true, true, fmt.Errorf("commit outcome unavailable")
	if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
		t.Fatal("unknown outcome was guessed")
	}
	o.stateHidden, o.hideStateAfterCommit, o.commitErr = false, false, nil
	ready, err := s.ArchiveReady(t.Context(), "run", "workflow")
	requireArchiveOK(t, err)
	if ready || s.seal != nil {
		t.Fatal("confirmed absence blocked other archive owners", ready, s.seal)
	}
}
