package service

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

func publicResourceWait(d *stepmodel.NativeDiagnostic, constraints []string) *stepmodel.ResourceWaitFact {
	w := d.ResourceWait
	if !slices.Contains([]string{"node", "node_deadline"}, d.Cause) || d.Source != "pod" || w == nil || w.Request < 0 {
		return nil
	}
	if w.Resource != "node" && ((w.Resource != "cpu" && w.Resource != "memory") || !slices.Contains(constraints, w.Resource)) {
		return nil
	}
	if d.Cause == "node" && (w.Since.IsZero() || w.Request <= 0) {
		return nil
	}
	copy := *w
	return &copy
}

// Age waits at read time; elapsed display text never causes observation writes.
func (s *Service) projectResourceWait(v *stepmodel.RunSummary, now time.Time) {
	if terminal(v.Status) {
		return
	}
	var cpu, memory int64
	if s.c.ResourceAllocatable != nil && (resourceWaitReason(v.DisplayReason, v.Diagnostic) || slices.ContainsFunc(v.Steps, queuedResourceWait)) {
		cpu, memory = s.c.ResourceAllocatable()
	}
	if resourceWaitReason(v.DisplayReason, v.Diagnostic) {
		line := resourceWaitDetail(v.Diagnostic, now, cpu, memory)
		v.Detail = strings.TrimSpace(v.Detail + "\n" + line)
	}
	for i := range v.Steps {
		step := &v.Steps[i]
		if queuedResourceWait(*step) {
			line := resourceWaitDetail(step.Diagnostic, now, cpu, memory)
			step.Detail = strings.TrimSpace(step.Detail + "\n" + line)
		}
	}
}

func queuedResourceWait(step stepmodel.RunStep) bool {
	return step.Status == stepmodel.StepQueued && resourceWaitReason(step.DisplayReason, step.Diagnostic)
}

// A volume pin that waits for CPU or memory is that resource wait with its node named.
func resourceWaitReason(reason string, d *stepmodel.NativeDiagnostic) bool {
	if stepmodel.ResourceWait(reason) {
		return true
	}
	pinned, _ := stepmodel.VolumeWait(d)
	return pinned != "" && pinned == reason && d.ResourceWait != nil && (d.ResourceWait.Resource == "cpu" || d.ResourceWait.Resource == "memory")
}

func resourceWaitDetail(d *stepmodel.NativeDiagnostic, now time.Time, cpu, memory int64) string {
	if d == nil || d.ResourceWait == nil {
		return ""
	}
	w := d.ResourceWait
	age := max(time.Duration(0), now.Sub(w.Since))
	name := "memory"
	allocatable := memory
	if w.Resource == "cpu" {
		name = "CPU"
		allocatable = cpu
	}
	line := "Waiting " + waitDuration(age) + " for " + waitQuantity(w.Request, w.Resource) + " " + name
	if allocatable > 0 {
		line += "; an observed node has " + waitQuantity(allocatable, w.Resource) + " allocatable"
	}
	return line + "."
}

func resourceWaitAdvisory(v stepmodel.RunSummary, now time.Time) string {
	if terminal(v.Status) || !resourceWaitReason(v.DisplayReason, v.Diagnostic) || v.Diagnostic == nil || v.Diagnostic.ResourceWait == nil || now.Sub(v.Diagnostic.ResourceWait.Since) <= 30*time.Minute {
		return ""
	}
	return resourceWaitRequestAdvice(v.Diagnostic)
}

func resourceWaitRequestAdvice(d *stepmodel.NativeDiagnostic) string {
	both := bothResourceShortages(d.Constraints)
	return stepmodel.ResourceRequestAdvice(both || d.ResourceWait.Resource == "cpu", both || d.ResourceWait.Resource == "memory")
}

func bothResourceShortages(constraints []string) bool {
	return slices.Contains(constraints, "cpu") && slices.Contains(constraints, "memory")
}

func waitDuration(age time.Duration) string {
	if age < time.Minute {
		return "less than 1 min"
	}
	minutes := int64(age / time.Minute)
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d h", minutes/60)
	}
	return fmt.Sprintf("%d h %d min", minutes/60, minutes%60)
}

func waitQuantity(value int64, resource string) string {
	if resource == "cpu" {
		return strconv.FormatFloat(float64(value)/1000, 'f', -1, 64)
	}
	if value >= 1<<30 {
		return fmt.Sprintf("%.1f GiB", float64(value)/(1<<30))
	}
	return fmt.Sprintf("%.1f MiB", float64(value)/(1<<20))
}
