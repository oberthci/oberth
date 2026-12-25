package service

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Name a stored eviction without changing the frozen exclusion or verdict.
func nameReplacementCause(r stateport.Run, record *apicontract.RunRecord, values stateport.NativeTimingBatch) {
	frozen := r.Origin.AssistanceExclusion
	value, ok := values.Steps[frozen.Step]
	if !ok || r.Origin.NativeUID() == "" || value.WorkflowUID != r.Origin.NativeUID() {
		return
	}
	cause := evictionCause(value.Attempts)
	if cause == "" {
		return
	}
	if record.AssistanceHeader.Reason == "" {
		record.AssistanceHeader = model.AssistanceExclusion{Reason: frozen.Reason, Step: r.StepNames().StepSelector(assistanceStepName(*record, frozen.Step))}
	}
	record.AssistanceHeader.Cause = cause
}

func evictionWords(resource string) string {
	switch resource {
	case "disk_pressure":
		return "disk pressure"
	case "memory_pressure":
		return "memory pressure"
	case "pid_pressure":
		return "process pressure"
	}
	return ""
}

// evictionCause names the first evicted attempt. It says the Pod was restarted
// before main started only when a later attempt exists and main never started.
func evictionCause(attempts []stepmodel.NativeAttemptTiming) string {
	for i, a := range attempts {
		if !a.Evicted {
			continue
		}
		cause := "evicted"
		if words := evictionWords(a.EvictionResource); words != "" {
			cause += ": " + words
		}
		if i < len(attempts)-1 && mainNeverStarted(a) {
			cause += "; restarted before main started"
		}
		return cause
	}
	return ""
}

func mainNeverStarted(a stepmodel.NativeAttemptTiming) bool {
	found := false
	for _, c := range a.Containers {
		if c.Name != "main" {
			continue
		}
		found = true
		if c.Started != nil || c.CommandStarted != nil {
			return false
		}
	}
	return found
}
