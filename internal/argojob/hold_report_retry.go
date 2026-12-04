package argojob

import (
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

const holdReportGrace = 15 * time.Second
const holdReportRetryCap = 8 * time.Second

func holdReportDiagnostic(o *Observation, err error) {
	if err == nil {
		return
	}
	if o.Diagnostic == nil {
		o.Diagnostic = &stepmodel.NativeDiagnostic{}
	}
	o.Diagnostic.HoldReportUnavailable = true
}

// Hold receipts have a clock budget independent of native observation errors.
// Informer bursts can improve steps and evidence without spending receipt retries.
func (e *Executor) holdReportRetry(t *tracking, err error) bool {
	t.holdReportError = err
	if err == nil {
		t.holdReportRetryAt, t.holdReportUntil = time.Time{}, time.Time{}
		t.holdReportBackoff = 0
		return true
	}
	now := e.config.Now()
	if t.holdReportUntil.IsZero() {
		t.holdReportUntil = now.Add(holdReportGrace)
	}
	t.holdReportBackoff = min(max(time.Second, 2*t.holdReportBackoff), holdReportRetryCap)
	t.holdReportRetryAt = now.Add(t.holdReportBackoff)
	e.queue.AddAfter(t.binding.Workflow.Name, t.holdReportBackoff)
	return !now.Before(t.holdReportUntil)
}
