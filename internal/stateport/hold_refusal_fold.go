package stateport

import (
	"time"

	"github.com/oberthci/oberth/internal/model"
)

// HoldRefusalFold separates repeated public reasons from distinct bound attempts.
// Only a public reason starts a fold window. Evidence inside it cannot renew it.
type HoldRefusalFold struct {
	ReasonSeen, AttemptSeen bool
}

func (f *HoldRefusalFold) Observe(q HoldRefusal, a HoldAudit, age time.Duration) {
	if !q.Reported && (age < 0 || age >= time.Minute) {
		return
	}
	f.ReasonSeen = f.ReasonSeen || !a.FoldedRefusal
	if q.Generation == 0 || q.Reported {
		f.AttemptSeen = true
		return
	}
	f.AttemptSeen = f.AttemptSeen || (a.Cycle.Operation == "resume_refused") == q.Resume &&
		a.Cycle.ExecID == q.ExecID && refusalParticipant(a.Participant) == refusalParticipant(q.Participant)
}

type refusalSender struct{ label, client string }

func refusalParticipant(p *model.HoldParticipant) refusalSender {
	if p == nil {
		return refusalSender{}
	}
	return refusalSender{p.Label, p.ClientName}
}
