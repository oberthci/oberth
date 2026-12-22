package argojob

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

const holdResultPath = holdState + "/result.json"

// holdSignalReason starts the receipt of a helper that a signal stopped.
const holdSignalReason = "signal: "

// A native output preserves the final receipt after the helper socket closes,
// without replacing the authored command's termination message or outputs.
type holdTerminalResult struct {
	HeldSince    time.Time           `json:"held_since,omitzero"`
	OfferedAt    time.Time           `json:"offered_at,omitzero"`
	GoOn         bool                `json:"go_on,omitempty"`
	OriginalExit int                 `json:"original_exit,omitempty"`
	CPU          *stepmodel.CPUUsage `json:"cpu,omitempty"`
	PodUID       string              `json:"pod_uid"`
	Generation   int64               `json:"generation"`
	Outcome      string              `json:"outcome"`
	Reason       string              `json:"reason,omitempty"`
	Result       *model.HoldResult   `json:"result,omitempty"`
}

func addHoldResultOutput(t *wf.Template) {
	name := "oberth-hold-result"
	for slices.ContainsFunc(t.Outputs.Parameters, func(p wf.Parameter) bool { return p.Name == name }) {
		name += "-result"
	}
	t.Outputs.Parameters = append(t.Outputs.Parameters, wf.Parameter{Name: name, ValueFrom: &wf.ValueFrom{Path: holdResultPath, Default: wf.AnyStringPtr("")}})
}

func (o *holdOwner) saveResult() {
	o.mu.Lock()
	result := o.terminalResultLocked()
	o.mu.Unlock()
	saveTerminalResult(o.runtime.root, result)
}

func (o *holdOwner) terminalResultLocked() holdTerminalResult {
	result := holdTerminalResult{HeldSince: o.heldSince, OfferedAt: o.offeredAt, GoOn: o.goOn, OriginalExit: o.originalExit, PodUID: o.config.uid, Generation: o.generation, Outcome: o.outcome, Reason: o.endReason, CPU: o.runtime.cpu}
	if receipt, ok := o.results[o.generation]; ok {
		result.Result = &receipt
		if receipt.Outcome == "passed" {
			result.Outcome = "passed"
		}
	} else if receipt, ok := o.results[o.generation-1]; ok {
		result.Result = &receipt
	}
	if o.rerun != nil {
		result.OriginalExit = 0
		result.CPU = nil
	}
	return result
}

func saveTerminalResult(root string, result holdTerminalResult) {
	if root == "" {
		return
	}
	body, err := json.Marshal(result)
	if err != nil {
		return
	}
	file, err := os.CreateTemp(root, ".result-")
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.Write(body)
	if err == nil {
		// Argo's wait collector may run as a different UID.
		err = file.Chmod(0644)
	}
	closed := file.Close()
	if err == nil && closed == nil {
		_ = os.Rename(file.Name(), filepath.Join(root, "result.json"))
	}
}

func readHoldResult(w *wf.Workflow, n wf.NodeStatus, p *core.Pod, h *model.LiveHold) *holdTerminalResult {
	uid := h.PodUID
	if p != nil {
		if timingRestart(p, "main") != 0 {
			return nil
		}
		uid = string(p.UID)
	}
	result := nativeHoldResult(w, n, uid)
	if result == nil {
		return nil
	}
	h.Generation = result.Generation
	h.HeldSince, h.OfferedAt = result.HeldSince, result.OfferedAt
	h.ClockReason = holdEnding(projectionInput{w: w}, n, p, result.Reason)
	if stepmodel.HoldExpiryReason(h.ClockReason) {
		h.State = "expired"
	}
	if result.Outcome == "expired" {
		h.State = "expired"
	}
	if result.Result != nil {
		h.Results = []model.HoldResult{*result.Result}
	}
	return result
}

func nativeHoldResult(w *wf.Workflow, n wf.NodeStatus, uid string) *holdTerminalResult {
	t := nodeTemplate(w, n, admissioncontract.MaxNestingDepth)
	if t == nil || n.Outputs == nil || n.FailedPodRestarts > 0 || uid == "" {
		return nil
	}
	body := holdResultValue(t, n.Outputs)
	var result holdTerminalResult
	if len(body) > 4096 || json.Unmarshal([]byte(body), &result) != nil || !result.valid(uid) {
		return nil
	}
	return &result
}

func holdResultValue(t *wf.Template, outputs *wf.Outputs) string {
	for _, declaration := range t.Outputs.Parameters {
		if declaration.ValueFrom == nil || declaration.ValueFrom.Path != holdResultPath {
			continue
		}
		for _, output := range outputs.Parameters {
			if output.Name == declaration.Name && output.Value != nil {
				return output.Value.String()
			}
		}
	}
	return ""
}

func (r holdTerminalResult) valid(uid string) bool {
	if r.PodUID != uid || r.Generation < 1 || len(r.Reason) > 40 {
		return false
	}
	if r.Result != nil && !validHoldResult(*r.Result, r.Generation) {
		return false
	}
	switch r.Outcome {
	case "passed":
		return r.Result != nil && r.Result.Generation == r.Generation && r.Result.Outcome == "passed"
	case "expired", "":
		return true
	}
	return false
}

func validHoldResult(r model.HoldResult, generation int64) bool {
	return r.Generation > 0 && r.Generation <= generation && r.OperationID != "" && len(r.OperationID) <= 128 &&
		(r.Outcome == "passed" && r.ExitCode == 0 || r.Outcome == "failed" && r.ExitCode > 0 && r.ExitCode <= 255 || r.Outcome == "abandoned")
}
