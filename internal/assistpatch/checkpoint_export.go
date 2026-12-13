package assistpatch

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/publicerr"
)

const exportStorageReason = "patch export storage reclaimed"

// Source checkpoints have priority over their optional export snapshots. Decide
// which representation fits before publishing anything; never retry a write or
// weaken the global capacity check. The supplied export map receives only more
// restrictive decisions, so the repair owner can name them before dispatch.
func (c *Checkpoints) fitExportSnapshots(name string, body []byte, current Recovery) ([]byte, error) {
	capacityErr := c.capacity(name, len(body))
	if capacityErr == nil {
		return body, nil
	}
	if publicerr.Classify(capacityErr).Reason() != "assist checkpoint limit reached" {
		return nil, capacityErr
	}
	records, err := decodeCheckpoint(body)
	if err != nil {
		return nil, err
	}
	changed := false
	for i := range records {
		changed = reclaimExportBodies(&records[i]) || changed
	}
	if !changed {
		return nil, capacityErr
	}
	compact, err := json.Marshal(records)
	if err != nil {
		return nil, Unavailable()
	}
	if err := c.capacity(name, len(compact)); err != nil {
		return nil, err
	}
	for step, part := range records[len(records)-1].ExportParts {
		current.ExportParts[step] = part
	}
	return compact, nil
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
