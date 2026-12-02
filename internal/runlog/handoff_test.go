package runlog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/logcontract"
)

type archiveTestOwner struct {
	mu                                              sync.Mutex
	state                                           logcontract.ArchiveState
	commitErr                                       error
	commitBlock                                     func(context.Context) error
	unknownBlock                                    func(context.Context) error
	commitAbsent, hideStateAfterCommit, stateHidden bool
	readState                                       func(logcontract.ArchiveState) logcontract.ArchiveState
}

func (o *archiveTestOwner) ReopenArchive(context.Context, string) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.state.Receipt != "" {
		return 0, archiveSealed()
	}
	o.state.Generation++
	o.state.Handoff = nil
	return o.state.Generation, nil
}

func (o *archiveTestOwner) ArchiveState(context.Context, string) (logcontract.ArchiveState, error) {
	o.mu.Lock()
	state, hidden, hook := o.state, o.stateHidden, o.readState
	o.mu.Unlock()
	if hidden {
		return logcontract.ArchiveState{}, errors.New("SQL unavailable")
	}
	if hook != nil {
		state = hook(state)
	}
	return state, nil
}

func (o *archiveTestOwner) MarkArchiveUnknown(ctx context.Context, _ string) error {
	if o.unknownBlock != nil {
		if err := o.unknownBlock(ctx); err != nil {
			return err
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.state.CompletionUnknown = true
	o.state.Handoff = nil
	return nil
}

func (o *archiveTestOwner) CommitArchive(ctx context.Context, _ string, proof logcontract.ArchiveProof) error {
	if o.commitBlock != nil {
		if err := o.commitBlock(ctx); err != nil {
			return err
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if proof.Generation != o.state.Generation {
		return errors.New("stale generation")
	}
	if !o.commitAbsent {
		o.state.Handoff = &proof
	}
	o.stateHidden = o.hideStateAfterCommit
	return o.commitErr
}

func archiveStore(t *testing.T) (*Store, *archiveTestOwner) {
	t.Helper()
	s := newStore(t, 4096)
	o := &archiveTestOwner{}
	s.BindArchiveOwner(o)
	return s, o
}

func requireArchiveOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestArchiveHandoffDrainsCallbacksAndReopensGeneration(t *testing.T) {
	s, o := archiveStore(t)
	done, err := s.BeginDelivery(t.Context(), "run")
	requireArchiveOK(t, err)
	before, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	if err := s.CompleteArchive(t.Context(), "run", "workflow", true); err == nil {
		t.Fatal("in-flight delivery admitted handoff")
	}
	after, err := s.indexBytes("run")
	requireArchiveOK(t, err)
	if string(before) != string(after) {
		t.Fatal("refused seal changed index")
	}
	done()
	done()
	requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", true))
	first := *o.state.Handoff
	if !first.Empty || first.Generation == 0 {
		t.Fatal("empty handoff was not affirmative", first)
	}
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("new output")))
	if o.state.Handoff != nil || o.state.Generation <= first.Generation {
		t.Fatal("writer did not invalidate handoff before reopen", o.state)
	}
}

func TestArchiveHandoffReconcilesMissedSuccessAndFailure(t *testing.T) {
	for _, c := range []struct {
		name                string
		delivered, previous bool
	}{{"failure", false, true}, {"success", true, true}, {"fresh-success", true, false}} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := archiveStore(t)
			done, err := s.BeginDelivery(t.Context(), "run")
			requireArchiveOK(t, err)
			r := InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", FinishedAt: time.Unix(100, 0).UTC()}
			if c.previous {
				requireArchiveOK(t, s.RecordInfrastructure(t.Context(), r))
			}
			r.Delivered, r.FinishedAt = c.delivered, time.Unix(101, 0).UTC()
			requireArchiveOK(t, os.Chmod(s.directory, 0500))
			err = s.RecordInfrastructure(t.Context(), r)
			requireArchiveOK(t, os.Chmod(s.directory, 0700))
			if err == nil {
				t.Fatal("missed write was not injected")
			}
			done()
			requireArchiveOK(t, s.CompleteArchive(t.Context(), "run", "workflow", false))
			p, err := s.PrepareArchive(t.Context(), "run")
			requireArchiveOK(t, err)
			var got []InfrastructureReceipt
			requireArchiveOK(t, json.Unmarshal(p.Snapshot.Infrastructure, &got))
			if len(got) != 1 || !reflect.DeepEqual(got[0], r) {
				t.Fatal("missed delivery did not survive reconciliation", got, r)
			}
			_, err = p.Resolve(t.Context())
			requireArchiveOK(t, err)
		})
	}
}

func TestArchiveHandoffRestartDoesNotProveDeliveryDrain(t *testing.T) {
	o := &archiveTestOwner{}
	s, err := Open(t.Context(), t.TempDir(), 4096)
	requireArchiveOK(t, err)
	s.BindArchiveOwner(o)
	_, err = s.BeginDelivery(t.Context(), "run")
	requireArchiveOK(t, err)
	// The process dies with the accepted callback still unjoined.
	requireArchiveOK(t, s.Close())
	restarted, err := Open(t.Context(), s.directory, 4096)
	requireArchiveOK(t, err)
	defer func() { _ = restarted.Close() }()
	restarted.BindArchiveOwner(o)
	if err := restarted.CompleteArchive(t.Context(), "run", "workflow", true); err == nil {
		t.Fatal("empty process map proved a crashed callback")
	}
	if o.state.Handoff != nil {
		t.Fatal("unknown delivery created handoff")
	}
}

func TestArchiveHandoffUnknownAndReceiptBounds(t *testing.T) {
	s, _ := archiveStore(t)
	if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
		t.Fatal("missing index proved completion")
	}
	requireArchiveOK(t, s.lockWrite(t.Context(), "run"))
	saved := index{RunID: "run", Infrastructure: make([]InfrastructureReceipt, logcontract.MaxInfrastructureRecords+1)}
	for i := range saved.Infrastructure {
		saved.Infrastructure[i] = InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source"}
	}
	err := s.save("run", saved)
	s.unlock()
	requireArchiveOK(t, err)
	if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil {
		t.Fatal("oversized archive was truncated into handoff")
	}
}

func TestArchiveHandoffSQLWaitLeavesOtherWritersFree(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "run", []byte("old")))
	// Admit the unrelated generation before blocking the SQL owner.
	requireArchiveOK(t, s.Append(t.Context(), "other", []byte("live")))
	started, release := make(chan struct{}), make(chan struct{})
	o.commitBlock = func(context.Context) error { close(started); <-release; return nil }
	finished := make(chan error, 1)
	go func() { finished <- s.CompleteArchive(t.Context(), "run", "workflow", false) }()
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := s.Append(ctx, "other", []byte(" progress"))
	sealedErr := s.Append(ctx, "run", []byte("late"))
	close(release)
	requireArchiveOK(t, err)
	if sealedErr == nil {
		t.Fatal("sealed writer bypassed handoff")
	}
	requireArchiveOK(t, <-finished)
}

func TestArchiveHandoffRejectsSerializedOverflow(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.lockWrite(t.Context(), "run"))
	saved := index{RunID: "run", Infrastructure: make([]InfrastructureReceipt, 512)}
	for i := range saved.Infrastructure {
		saved.Infrastructure[i] = InfrastructureReceipt{RunID: "run", WorkflowUID: "workflow", NodeID: "node", PodUID: "pod", Kind: "source", Step: strings.Repeat("s", 4096)}
	}
	err := s.save("run", saved)
	s.unlock()
	requireArchiveOK(t, err)
	if err := s.CompleteArchive(t.Context(), "run", "workflow", false); err == nil || o.state.Handoff != nil {
		t.Fatal("oversized serialized snapshot admitted", err)
	}
}

func (o *archiveTestOwner) BeginArchiveTrim(ctx context.Context, id string) (*logcontract.ArchiveProof, error) {
	state, err := o.ArchiveState(ctx, id)
	if err != nil || state.Receipt != "" || state.CompletionUnknown {
		return nil, err
	}
	return state.Handoff, nil
}
