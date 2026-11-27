package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
)

func (e *Executor) writeEvidence(ctx context.Context, id string, o Observation) error {
	if len(o.Nodes) == 0 {
		return nil
	}
	sequence, err := e.config.Progress.BeginEvidence(ctx, stateport.Action{}, stateport.EvidenceStart{RunID: id, Nodes: len(o.Nodes)})
	if err != nil {
		return err
	}
	for offset := 0; offset < len(o.Nodes); offset += 128 {
		batch := stateport.NodeBatch{RunID: id, Sequence: sequence, Offset: offset, Nodes: o.Nodes[offset:min(offset+128, len(o.Nodes))]}
		if err = e.config.Progress.PutNodes(ctx, stateport.Action{}, batch); err != nil {
			return err
		}
	}
	if o.Complete {
		return e.config.Progress.CompleteEvidence(ctx, stateport.Action{}, stateport.EvidenceCompletion{RunID: id, Sequence: sequence})
	}
	return nil
}

func (e *Executor) finishTracking(ctx context.Context, t *tracking) {
	e.collectFinished(t)
	if err := e.sealTiming(ctx, t); err != nil {
		e.logError(ctx, t.binding.RunID, err)
	}
	e.retire(t)
}
