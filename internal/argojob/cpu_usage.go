package argojob

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (e *Executor) typicalCPU(repo int64) func(context.Context, []string) map[string]float64 {
	history, ok := e.config.Timing.(interface {
		TypicalCPU(context.Context, int64, []string) (map[string]float64, error)
	})
	if !ok {
		return nil
	}
	return func(ctx context.Context, names []string) map[string]float64 {
		values, err := history.TypicalCPU(ctx, repo, names)
		if err != nil {
			e.config.Logger.WarnContext(ctx, "CPU history unavailable", "error", err)
			return nil
		}
		return values
	}
}

func readCPUStat(path string) (uint64, bool) {
	if path == "" {
		path = "/sys/fs/cgroup/cpu.stat"
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "usage_usec" {
			value, err := strconv.ParseUint(fields[1], 10, 64)
			return value, err == nil
		}
	}
	return 0, false
}

func (r *holdRuntime) finishCPUUsage(start uint64, known, canceled bool, uid string) {
	end, finished := readCPUStat(r.cpuStatPath)
	if !known || !finished || end < start || r.commandDuration <= 0 || canceled {
		return
	}
	r.cpu = &stepmodel.CPUUsage{CPUSeconds: float64(end-start) / 1e6, WallSeconds: r.commandDuration.Seconds()}
	saveTerminalResult(r.root, holdTerminalResult{PodUID: uid, CPU: r.cpu})
}

// Only the declared wrapper output may supply a sample.
func wrapperCPUResult(w *wf.Workflow, node wf.NodeStatus) *holdTerminalResult {
	if node.Outputs == nil || node.FailedPodRestarts != 0 || !holdArmed(w, node) {
		return nil
	}
	template := nodeTemplate(w, node, admissioncontract.MaxNestingDepth)
	body := holdResultValue(template, node.Outputs)
	var result holdTerminalResult
	if len(body) > 4096 || json.Unmarshal([]byte(body), &result) != nil || result.CPU == nil {
		return nil
	}
	if !result.CPU.Valid() {
		return nil
	}
	return &result
}

// Copy on a newly bound sample; retained attempts stay immutable.
func recordCPUUsage(result *holdTerminalResult, attempt *stepmodel.NativeAttemptTiming) bool {
	if result == nil || attempt.PodUID == "" || result.PodUID != attempt.PodUID {
		return false
	}
	for i, c := range attempt.Containers {
		if c.Name == "main" && c.Restart == 0 && c.CPU == nil && !c.Inconsistent {
			attempt.Containers = slices.Clone(attempt.Containers)
			attempt.Containers[i].CPU = new(*result.CPU)
			return true
		}
	}
	return false
}

func (t *timingOwner) snapshotCPU(w *wf.Workflow, event argowatch.NativeObservation) {
	for path, current := range t.steps {
		value, changed := current, false
		for i, attempt := range current.Attempts {
			result := wrapperCPUResult(w, w.Status.Nodes[attempt.NodeID])
			if recordCPUUsage(result, &attempt) {
				if !changed {
					value.Attempts = slices.Clone(current.Attempts)
				}
				value.Attempts[i], changed = attempt, true
			}
		}
		if changed {
			t.commitRow(path, current, value, event)
		}
	}
}
