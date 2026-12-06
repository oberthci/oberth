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
	if d.Cause != "node" || d.Source != "pod" || w == nil || w.Since.IsZero() || w.Request <= 0 ||
		(w.Resource != "cpu" && w.Resource != "memory") || !slices.Contains(constraints, w.Resource) {
		return nil
	}
	copy := *w
	copy.Allocatable = max(0, copy.Allocatable)
	return &copy
}

// Age waits at read time; elapsed display text never causes observation writes.
func projectResourceWait(v *stepmodel.RunSummary, now time.Time) {
	v.Advisory = ""
	if !terminal(v.Status) && stepmodel.ResourceWait(v.DisplayReason) {
		line, advisory := resourceWaitDetail(v.Diagnostic, now)
		v.Detail = strings.TrimSpace(v.Detail + "\n" + line)
		v.Advisory = advisory
	}
	for i := range v.Steps {
		step := &v.Steps[i]
		if step.Status == stepmodel.StepQueued && stepmodel.ResourceWait(step.DisplayReason) {
			line, _ := resourceWaitDetail(step.Diagnostic, now)
			step.Detail = strings.TrimSpace(step.Detail + "\n" + line)
		}
	}
}

func resourceWaitDetail(d *stepmodel.NativeDiagnostic, now time.Time) (string, string) {
	if d == nil || d.ResourceWait == nil {
		return "", ""
	}
	w := d.ResourceWait
	age := max(time.Duration(0), now.Sub(w.Since))
	name := "memory"
	if w.Resource == "cpu" {
		name = "CPU"
	}
	line := "Waiting " + waitDuration(age) + " for " + waitQuantity(w.Request, w.Resource) + " " + name
	if w.Allocatable > 0 {
		line += "; an observed node has " + waitQuantity(w.Allocatable, w.Resource) + " allocatable"
	}
	advisory := ""
	if age > 30*time.Minute {
		advisory = "Consider a lower " + name + " request in YAML."
	}
	return line + ".", advisory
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
	for _, unit := range []struct {
		bytes int64
		name  string
	}{{1 << 60, "EiB"}, {1 << 50, "PiB"}, {1 << 40, "TiB"}, {1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if value >= unit.bytes && value%unit.bytes == 0 {
			return strconv.FormatInt(value/unit.bytes, 10) + " " + unit.name
		}
	}
	return strconv.FormatInt(value, 10) + " bytes"
}
