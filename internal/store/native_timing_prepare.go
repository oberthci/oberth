package store

import (
	"encoding/hex"
	"slices"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type nativeTimingWrite struct {
	run, uid               string
	pathsJSON, digestsJSON string
	workflow               timingRow
	steps                  []timingRow
	details                []timingDetailRow
}

// Payload work needs no database authority. Finish it before taking the writer;
// binding, sequence and retained budgets are still checked in the transaction.
func prepareNativeTiming(batch stateport.NativeTimingBatch) (nativeTimingWrite, error) {
	out := nativeTimingWrite{run: batch.RunID, uid: batch.Workflow.WorkflowUID}
	out.workflow = prepareTimingRow(batch.RunID, "workflow", "", batch.Workflow)
	paths := make([]string, 0, len(batch.Steps))
	for path, value := range batch.Steps {
		if value.WorkflowUID != batch.Workflow.WorkflowUID || value.Process != batch.Workflow.Process || value.Sequence > batch.Workflow.Sequence {
			return out, refuse(bindingChanged, nil)
		}
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for i, path := range paths {
		row := prepareTimingRow(batch.RunID, "step", path, batch.Steps[path])
		out.steps = append(out.steps, row)
		paths[i] = row.key
	}
	out.pathsJSON = encode(paths)
	digests := make([]string, 0, len(batch.Details))
	for _, detail := range batch.Details {
		if detail.Message != "" {
			detail = stateport.BoundNativeDetail(detail.Message)
		}
		if !validNativeDetail(detail) {
			return out, refuse(invalid, nil)
		}
		out.details = append(out.details, timingDetailRow{run: batch.RunID, detail: detail, body: encode(detail)})
		digests = append(digests, detail.Digest)
	}
	out.digestsJSON = encode(digests)
	return out, nil
}

func prepareTimingRow(run, kind, path string, value stepmodel.NativeTiming) timingRow {
	value = stateport.BoundNativeTiming(value, path)
	return timingRow{run: run, kind: kind, path: path, key: hex.EncodeToString([]byte(path)), value: value, body: encode(value)}
}
