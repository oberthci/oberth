package fake

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (m *runMemory) holdOffer(r stateport.Run, q stateport.HoldAction) error {
	if r.Origin.NativeUID() != q.Cycle.NativeUID {
		return runProblem(publicerr.Conflict)
	}
	for i := len(m.audits) - 1; i >= 0; i-- {
		row := m.audits[i]
		if row.ResourceID != q.RunID || row.ResourceType != "run" || row.Action != "run.assist" {
			continue
		}
		var v stateport.HoldAudit
		if err := json.Unmarshal([]byte(row.Details), &v); err != nil {
			return err
		}
		if !sameHoldOffer(v, q) {
			continue
		}
		if stateport.HoldOfferRecorded(v.Cycle.Outcome, q.Cycle.Outcome) {
			return noRunChange{}
		}
		break
	}
	m.appendAudit(model.AuditAction{Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(q.Audit(""))})
	return nil
}

func sameHoldOffer(v stateport.HoldAudit, q stateport.HoldAction) bool {
	return v.Kind == "offer" && v.NodeID == q.NodeID && v.PodUID == q.PodUID && v.Cycle != nil && v.Cycle.NativeUID == q.Cycle.NativeUID && v.Cycle.Generation == q.Cycle.Generation
}
