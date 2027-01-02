package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const stepReportBytes = 64 << 10
const runReportBytes = 256 << 10

// A schedule may use secrets. Only the two public outcomes can leave the node.
func scheduleOutcome(name string, n wf.NodeStatus) string {
	if name == "" || n.Phase != wf.NodeSucceeded || n.Outputs == nil {
		return ""
	}
	for _, p := range n.Outputs.Parameters {
		if p.Name == name && p.Value != nil {
			switch p.Value.String() {
			case "ran":
				return "ran"
			case "skipped":
				return "skipped"
			default:
				return "invalid"
			}
		}
	}
	return ""
}

func stepReport(name string, n wf.NodeStatus) *stepmodel.StepReport {
	if name == "" || n.Outputs == nil || !n.Fulfilled() {
		return nil
	}
	for _, p := range n.Outputs.Parameters {
		if p.Name != name || p.Value == nil {
			continue
		}
		value := p.Value.String()
		if len(value) > stepReportBytes {
			return &stepmodel.StepReport{Parameter: name, Reason: "report exceeds 64 KiB"}
		}
		return &stepmodel.StepReport{Parameter: name, Value: value}
	}
	return nil
}

// Apply the run bound in plan order after folding retries and dynamic steps.
func boundReports(steps []stepmodel.RunStep) {
	left := runReportBytes
	for _, s := range steps {
		r := s.Report
		if r == nil {
			continue
		}
		if len(r.Value) > left {
			r.Value, r.Reason = "", "run reports exceed 256 KiB"
		}
		left -= len(r.Value)
	}
}
