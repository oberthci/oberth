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
	steps       map[string]string
	details     map[string]bool
	changed     bool
	omitted     stepmodel.NativeOmissions
}

func writeNativeTiming(ctx context.Context, tx timingTransaction, batch nativeTimingWrite) error {
	budget := nativeTimingBudget{}
	previous, err := validateNativeTiming(ctx, tx, batch, &budget)
	if err != nil {
		return err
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

func validateNativeTiming(ctx context.Context, tx timingTransaction, batch nativeTimingWrite, budget *nativeTimingBudget) (string, error) {
	var body string
	var previous sql.NullString
	var steps, details string
	var expired bool
	err := tx.StmtContext(ctx, tx.queries.binding).QueryRowContext(ctx,
		sql.Named("run", batch.run), sql.Named("before", tx.before), sql.Named("keys", len(batch.steps) > 0), sql.Named("dictionary", len(batch.details) > 0),
		sql.Named("paths", batch.pathsJSON), sql.Named("digests", batch.digestsJSON),
	).Scan(&body, &previous, &budget.keys, &budget.bytes, &steps, &details, &expired)
	if err != nil {
		return "", databaseError(err)
	}
	var origin model.RunOrigin
	if err := json.Unmarshal([]byte(body), &origin); err != nil {
		return "", undecodable(runRecord, err)
	}
	uid := origin.NativeUID()
	if uid == "" || batch.uid != uid {
		return "", refuse(bindingChanged, nil)
	}
	if expired {
		return "", unchanged{}
	}
	if err := json.Unmarshal([]byte(steps), &budget.steps); err != nil {
		return "", undecodable(timingRecord, err)
	}
	var digests []string
	if err := json.Unmarshal([]byte(details), &digests); err != nil {
		return "", undecodable(timingRecord, err)
	}
	budget.details = make(map[string]bool, len(digests))
	for _, digest := range digests {
		budget.details[digest] = true
	}
	return previous.String, nil
}

func writeNativeDetails(ctx context.Context, tx timingTransaction, batch nativeTimingWrite, budget *nativeTimingBudget) error {
	for _, detail := range batch.details {
		written, omitted, err := writeTimingDetail(ctx, tx, detail, budget)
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
		written, omitted, err := writeStepTiming(ctx, tx, row, budget)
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
