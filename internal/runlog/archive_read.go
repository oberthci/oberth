package runlog

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

// lockRead returns with the gate held. A seal transition forces a fresh SQL
// routing decision, closing the read-before-transfer/lock-after-transfer race.
func (s *Store) lockRead(ctx context.Context, id string) (logcontract.ArchiveState, error) {
	var state logcontract.ArchiveState
	for {
		if err := s.lock(ctx); err != nil {
			return state, err
		}
		if s.owner == nil {
			return state, nil
		}
		epoch := s.epoch
		s.unlock()
		var err error
		state, err = s.owner.ArchiveState(ctx, id)
		if err != nil {
			return state, err
		}
		if err := s.lock(ctx); err != nil {
			return state, err
		}
		if epoch != s.epoch {
			s.unlock()
			continue
		}
		if state.Receipt == "" && s.seal != nil && s.seal.id == id && s.seal.transfer {
			s.unlock()
			return state, archiveSealed()
		}
		return state, nil
	}
}

func archiveReadError(state logcontract.ArchiveState) error {
	if state.Receipt == "" {
		return nil
	}
	if state.Completed {
		return publicerr.New(publicerr.Conflict, purgedReason, purgedRemedy, nil)
	}
	return publicerr.New(publicerr.Conflict, archiveReconcileReason, archiveSealedRemedy, nil)
}

func transferredInfrastructure(id string, state logcontract.ArchiveState) ([]InfrastructureReceipt, error) {
	if state.Snapshot == nil {
		return nil, storage(deliveryEvidenceUnavailableReason, nil)
	}
	var entries []InfrastructureReceipt
	if err := json.Unmarshal(state.Snapshot.Infrastructure, &entries); err != nil {
		return nil, storage(deliveryEvidenceUnavailableReason, err)
	}
	for _, r := range entries {
		if !r.valid() || r.RunID != id {
			return nil, storage(deliveryEvidenceUnavailableReason, nil)
		}
	}
	return slices.DeleteFunc(entries, func(r InfrastructureReceipt) bool { return r.Delivered }), nil
}
