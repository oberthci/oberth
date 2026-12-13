package assistpatch

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/publicerr"
)

const exportStorageReason = "patch export storage reclaimed"

// Source checkpoints have priority over their optional export snapshots. Decide
// which representation fits before publishing anything; never retry a write or
// weaken the global capacity check. The supplied export map receives only more
// restrictive decisions, so the repair owner can name them before dispatch.
func (c *Checkpoints) fitExportSnapshots(ctx context.Context, name string, body []byte, current Recovery) ([]byte, error) {
	// Bound the size of every optional-bearing published file and leave enough
	// physical space to atomically replace any such file with its source-only form.
	admissionErr := c.capacity(name, len(body)+checkpointSourceHeadroom)
	if admissionErr == nil && len(body) <= checkpointSourceHeadroom {
		return body, nil
	}
	if admissionErr != nil && !checkpointCapacityRefusal(admissionErr) {
		return nil, admissionErr
	}
	records, err := decodeCheckpoint(body)
	if err != nil {
		return nil, err
	}
	for i := range records {
		reclaimExportBodies(&records[i])
	}
	compact, err := json.Marshal(records)
	if err != nil {
		return nil, Unavailable()
	}
	// Reclaim already-published optional bodies before this mandatory source save
	// consumes their reserved compaction headroom. Every write still charges old+new.
	if err := c.reclaimPublishedExports(ctx); err != nil {
		return nil, err
	}
	if err := c.capacity(name, len(compact)); err != nil {
		return nil, err
	}
	for step, part := range records[len(records)-1].ExportParts {
		current.ExportParts[step] = part
	}
	return compact, nil
}

func checkpointCapacityRefusal(err error) bool {
	var runLimit *checkpointRunLimit
	return !errors.As(err, &runLimit) && publicerr.Classify(err).Reason() == "assist checkpoint limit reached"
}

// A live memory state may predate disk compaction by a different run's save.
// Restoring optional bodies from that state cannot erase a persisted unknown origin.
func inheritExportRestriction(current *Recovery, prior Recovery) {
	for _, part := range prior.ExportParts {
		if part.Reason == "" || len(part.Files) != 0 {
			continue
		}
		if len(current.ExportParts) == 0 {
			current.ExportParts = map[string]ExportPart{"": {Reason: part.Reason}}
		}
		for step, next := range current.ExportParts {
			next.Files, next.CheckedDigest = nil, ""
			if next.Reason == "" {
				next.Reason = part.Reason
			}
			current.ExportParts[step] = next
		}
		current.CheckedDigest = ""
		return
	}
}

func reclaimExportBodies(r *Recovery) bool {
	changed := false
	for step, part := range r.ExportParts {
		if len(part.Files) == 0 {
			continue
		}
		part.Files = nil
		part.CheckedDigest = ""
		if part.Reason == "" {
			part.Reason = exportStorageReason
		}
		r.ExportParts[step] = part
		changed = true
	}
	if changed {
		r.CheckedDigest = ""
	}
	return changed
}
