package service

import (
	"context"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// nameReplacementCause puts a stored eviction beside a frozen "pod replaced"
// exclusion. It reads the excluded step's native timing and changes no verdict.
func (s *Service) nameReplacementCause(ctx context.Context, r stateport.Run, record *apicontract.RunRecord) error {
	frozen := r.Origin.AssistanceExclusion
	if s.c.Timing == nil || frozen.Reason != model.AssistancePodReplaced || !terminal(r.Status) {
		return nil
	}
	values, err := s.c.Timing.RunTiming(ctx, r.ID, []string{frozen.Step})
	if err != nil {
		return err
	}
	value, ok := values.Steps[frozen.Step]
	if !ok || r.Origin.NativeUID() == "" || value.WorkflowUID != r.Origin.NativeUID() {
		return nil
	}
	cause := evictionCause(value.Attempts)
	if cause == "" {
		return nil
	}
	if record.AssistanceHeader.Reason == "" {
		record.AssistanceHeader = model.AssistanceExclusion{Reason: frozen.Reason, Step: r.StepNames().StepSelector(assistanceStepName(*record, frozen.Step))}
	}
	record.AssistanceHeader.Cause = cause
	return nil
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
	for _, c := range a.Containers {
		if c.Name == "main" {
			return c.Started == nil && c.CommandStarted == nil
		}
	}
	return false
}
