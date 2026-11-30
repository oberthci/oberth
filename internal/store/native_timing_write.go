package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type nativeTimingBudget struct {
	keys, bytes int
	changed     bool
	omitted     stepmodel.NativeOmissions
}

func writeNativeTiming(ctx context.Context, tx timingTransaction, batch nativeTimingWrite) error {
	previous, err := validateNativeTiming(ctx, tx, batch)
	if err != nil {
		return err
	}
	budget := nativeTimingBudget{}
	if len(batch.steps) > 0 {
		if err := tx.StmtContext(ctx, tx.queries.keys).QueryRowContext(ctx, batch.run).Scan(&budget.keys); err != nil {
			return databaseError(err)
		}
	}
	if len(batch.details) > 0 {
		if err := tx.StmtContext(ctx, tx.queries.bytes).QueryRowContext(ctx, batch.run).Scan(&budget.bytes); err != nil {
			return databaseError(err)
		}
	}
	if err := writeNativeDetails(ctx, tx, batch, &budget); err != nil {
		return err
	}
	if err := writeNativeStepTimings(ctx, tx, batch, &budget); err != nil {
		return err
	}
	batch.workflow.omitted = budget.omitted
	written, err := updateTimingRow(ctx, tx, batch.workflow, previous)
	if err != nil {
		return err
	}
	if !budget.changed && !written {
		return unchanged{}
	}
	return nil
}

func validateNativeTiming(ctx context.Context, tx timingTransaction, batch nativeTimingWrite) (string, error) {
	var body string
	var previous sql.NullString
	err := tx.StmtContext(ctx, tx.queries.binding).QueryRowContext(ctx, batch.run).Scan(&body, &previous)
	if err != nil {
		return "", databaseError(err)
	}
	var origin model.RunOrigin
	if err := json.Unmarshal([]byte(body), &origin); err != nil {
		return "", refuse(corrupt, err)
	}
	uid := origin.NativeUID()
	if uid == "" || batch.uid != uid {
		return "", refuse(bindingChanged, nil)
	}
	return previous.String, nil
}

func writeNativeDetails(ctx context.Context, tx timingTransaction, batch nativeTimingWrite, budget *nativeTimingBudget) error {
	for _, detail := range batch.details {
		written, omitted, err := writeTimingDetail(ctx, tx, detail, &budget.bytes)
		if err != nil {
			return err
		}
		budget.changed = budget.changed || written
		if omitted {
			budget.omitted.Details++
		}
	}
	return nil
}

func writeNativeStepTimings(ctx context.Context, tx timingTransaction, batch nativeTimingWrite, budget *nativeTimingBudget) error {
	for _, row := range batch.steps {
		written, omitted, err := writeStepTiming(ctx, tx, row, &budget.keys)
		if err != nil {
			return err
		}
		budget.omitted.Keys += uint64(omitted)
		budget.changed = budget.changed || written
	}
	return nil
}

func validNativeDetail(detail stateport.NativeDetail) bool {
	digest, err := hex.DecodeString(detail.Digest)
	return err == nil && len(digest) == 32 && detail.Bytes >= 0 && (detail.Message != "" || detail.Bytes == 0 || detail.NotRetained)
}
