package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type nativeTimingBudget struct {
	keys, bytes int
	changed     bool
	workflow    stepmodel.NativeTiming
	omitted     stepmodel.NativeOmissions
}

func writeNativeTiming(ctx context.Context, tx timingTransaction, batch stateport.NativeTimingBatch) error {
	if err := validateNativeTiming(ctx, tx.Tx, batch); err != nil {
		return err
	}
	budget := nativeTimingBudget{workflow: batch.Workflow.Clone()}
	if len(batch.Steps) > 0 {
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM native_timing WHERE run_id=? AND kind='step'`, batch.RunID).Scan(&budget.keys); err != nil {
			return databaseError(err)
		}
	}
	if len(batch.Details) > 0 {
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(length(CAST(value AS BLOB))+length(path)),0) FROM native_timing WHERE run_id=? AND kind='detail'`, batch.RunID).Scan(&budget.bytes); err != nil {
			return databaseError(err)
		}
	}
	if err := writeNativeDetails(ctx, tx.Tx, batch, &budget); err != nil {
		return err
	}
	if err := writeNativeStepTimings(ctx, tx, batch, &budget); err != nil {
		return err
	}
	written, err := writeTimingRow(ctx, tx, timingRow{run: batch.RunID, kind: "workflow", value: stateport.BoundNativeTiming(budget.workflow, ""), omitted: budget.omitted})
	if err != nil {
		return err
	}
	if !budget.changed && !written {
		return unchanged{}
	}
	return nil
}

func validateNativeTiming(ctx context.Context, tx *sql.Tx, batch stateport.NativeTimingBatch) error {
	run, err := readRun(ctx, tx, batch.RunID, false)
	if err != nil {
		return err
	}
	if run.Origin.NativeUID() == "" || batch.Workflow.WorkflowUID != run.Origin.NativeUID() {
		return refuse(bindingChanged, nil)
	}
	for _, value := range batch.Steps {
		if value.WorkflowUID != run.Origin.NativeUID() || value.Process != batch.Workflow.Process || value.Sequence > batch.Workflow.Sequence {
			return refuse(bindingChanged, nil)
		}
	}
	return nil
}

func writeNativeDetails(ctx context.Context, tx *sql.Tx, batch stateport.NativeTimingBatch, budget *nativeTimingBudget) error {
	for _, detail := range batch.Details {
		written, omitted, err := writeTimingDetail(ctx, tx, timingDetailRow{batch.RunID, detail}, &budget.bytes)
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

func writeNativeStepTimings(ctx context.Context, tx timingTransaction, batch stateport.NativeTimingBatch, budget *nativeTimingBudget) error {
	paths := make([]string, 0, len(batch.Steps))
	for path := range batch.Steps {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		written, omitted, err := writeStepTiming(ctx, tx, timingRow{run: batch.RunID, kind: "step", path: path, value: stateport.BoundNativeTiming(batch.Steps[path], path)}, &budget.keys)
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
