package service

import (
	"cmp"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/stateport"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stepmodel"
)

const holdReportWarning = "Hold result reporting unavailable; assistance outcomes may be incomplete."

// NativeLogMeta projects a failed step's native diagnosis before it becomes
// public log metadata. Capture metadata and authorized command bytes are separate.
func NativeLogMeta(step stepmodel.RunStep, meta logcontract.Meta) logcontract.Meta {
	meta.Reason = diagnosticReason(step.DisplayReason, step.Diagnostic)
	meta.Detail, _ = projectNativeDetail(step.Detail, step.Diagnostic, step.FinishedAt)
	// This projection answers a log that could not be read, so it cannot point at one.
	if causeUnknown(step.Status, meta.Reason, meta.Detail, step.Diagnostic) {
		meta.Reason = noticeNoLog
	}
	meta.Follow = false
	return meta
}

func schedulingDescription(cause string) string {
	switch cause {
	case "slot":
		return "The native controller postponed this Workflow at its run cap."
	case "lock":
		return "Native synchronization is waiting. Run oberth lock status for scoped holders."
	case "node":
		return "The scheduler reports that this Pod cannot currently be placed."
	case "quota_wait":
		return "Native admission refused the requested quota."
	case "quota":
		return "Native admission refused the requested quota."
	}
	return startupDescription(cause)
}

func startupDescription(cause string) string {
	switch cause {
	case "image":
		return "A required container image could not be started."
	case "startup":
		return "The Pod is waiting for its containers to start."
	case "disk_pressure":
		return "The Pod was evicted under node disk pressure.\nAsk an operator to free node disk space or move the workload."
	case "memory_pressure":
		return "The Pod was evicted under node memory pressure.\nAsk an operator to free node memory or move the workload."
	case "pid_pressure":
		return "The Pod was evicted under node process pressure.\nAsk an operator to reduce node process use or move the workload."
	}
	return infrastructureDescription(cause)
}

func infrastructureDescription(cause string) string {
	switch cause {
	case "source":
		return "Source delivery did not complete for this admitted step."
	case "secret":
		return "A required secret could not be delivered to this admitted step."
	case "deadline":
		return "The native step exceeded its deadline."
	case "init":
		return "An init container failed before the authored containers could start."
	case "oom":
		return "The container was terminated for exceeding available memory."
	}
	return ""
}

// Scoped run detail uses typed facts; only admins receive captured prose.
// Neither an unscoped actor nor an opaque retained string permits raw disclosure.
func projectNativeSummary(v *stepmodel.RunSummary, admin bool, workflowUID string) {
	v.Timing = nil
	reason := diagnosticReason(v.DisplayReason, v.Diagnostic)
	v.DisplayReason = reason
	if v.Status == stepmodel.RunPassed && stepmodel.NativeWait(v.DisplayReason) {
		v.DisplayReason, v.Diagnostic = "", nil
	}
	v.Detail, v.Diagnostic = projectRunNativeDetail(v.Detail, v.Diagnostic, v.FinishedAt, failureEvidenceAccess{admin, workflowUID})
	v.Detail = credentialDetail(v.DisplayReason, v.Detail)
	for i := range v.Steps {
		step := &v.Steps[i]
		step.Timing = nil
		reason := diagnosticReason(step.DisplayReason, step.Diagnostic)
		step.DisplayReason = reason
		if step.Status == stepmodel.StepUnknown && step.DisplayReason == "" {
			step.DisplayReason = reasonUnknown
		}
		if step.Status == stepmodel.StepPassed && stepmodel.NativeWait(step.DisplayReason) {
			step.DisplayReason, step.Diagnostic = "", nil
		}
		step.Detail, step.Diagnostic = projectFailureDetail(step.Detail, step.Diagnostic, step.FinishedAt, failureEvidenceAccess{admin, workflowUID})
		step.Detail = credentialDetail(step.DisplayReason, step.Detail)
		if causeUnknown(step.Status, step.DisplayReason, step.Detail, step.Diagnostic) {
			step.DisplayReason = noticeNoCause
		}
		if step.Diagnostic == nil {
			step.Logs = nil
			for j := range step.Attempts {
				step.Attempts[j].NodeID, step.Attempts[j].PodName = "", ""
			}
		}
	}
	if v.Failure != nil {
		v.Failure.NodeID = ""
		v.Failure.Retry.ReasonCode = ""
		v.Failure.Retry.Detail = ""
	}
}

func causeUnknown(status stepmodel.StepStatus, reason, detail string, diagnostic *stepmodel.NativeDiagnostic) bool {
	return status == stepmodel.StepFailed && reason == "" && detail == "" &&
		(diagnostic == nil || diagnostic.Evidence == "" && len(diagnostic.FailureFacts) == 0)
}

type failureEvidenceAccess struct {
	admin       bool
	workflowUID string
}

func projectRunNativeDetail(opaque string, diagnostic *stepmodel.NativeDiagnostic, finishedAt *time.Time, access failureEvidenceAccess) (string, *stepmodel.NativeDiagnostic) {
	detail, safe := projectFailureDetail(opaque, diagnostic, finishedAt, access)
	if diagnostic != nil && diagnostic.HoldReportUnavailable {
		detail = holdReportDetail(detail, diagnostic)
		if safe == nil {
			safe = &stepmodel.NativeDiagnostic{}
		}
		safe.HoldReportUnavailable = true
	}
	return detail, safe
}

func holdReportDetail(detail string, diagnostic *stepmodel.NativeDiagnostic) string {
	if diagnostic != nil && diagnostic.HoldReportUnavailable && !strings.Contains(detail, holdReportWarning) {
		return strings.TrimSpace(detail + "\n" + holdReportWarning)
	}
	return detail
}

func credentialDetail(reason, detail string) string {
	if reason == admissioncontract.CredentialUnverifiedReason {
		return strings.TrimSpace(detail + "\n" + admissioncontract.CredentialUnverifiedRemedy)
	}
	return detail
}

func projectFailureDetail(opaque string, diagnostic *stepmodel.NativeDiagnostic, finishedAt *time.Time, access failureEvidenceAccess) (string, *stepmodel.NativeDiagnostic) {
	detail, safe := projectNativeDetail(opaque, diagnostic, finishedAt)
	if diagnostic == nil || diagnostic.Evidence == "" && len(diagnostic.FailureFacts) == 0 {
		return detail, safe
	}
	evidence := "detail withheld: admin only\nask the operator for the raw evidence"
	if access.admin {
		evidence = diagnostic.Evidence
		for _, fact := range scopedFailureFacts(diagnostic.FailureFacts) {
			if fact.IsHoldEnding() {
				evidence += failureFactsDetail([]stepmodel.FailureFact{fact})
			}
		}
	} else {
		var facts []stepmodel.FailureFact
		if access.workflowUID != "" && diagnostic.WorkflowUID == access.workflowUID {
			facts = scopedFailureFacts(diagnostic.FailureFacts)
		}
		if !failureEvidenceAddsDetail(diagnostic.Evidence, facts) {
			evidence = "read the step log"
		}
		if len(facts) != 0 {
			if safe == nil {
				safe = &stepmodel.NativeDiagnostic{}
			}
			evidence += failureFactsDetail(facts)
			safe.FailureFacts = publicFailureFacts(facts)
		}
	}
	return strings.TrimSpace(detail + "\nFailure evidence:\n" + evidence), safe
}

func publicFailureFacts(facts []stepmodel.FailureFact) []stepmodel.FailureFact {
	for i := range facts {
		if facts[i].IsHoldEnding() {
			facts[i].Reason = cmp.Or(stepmodel.HoldEndOutcome(facts[i].Reason), facts[i].Reason)
		}
	}
	return facts
}

func failureFactsDetail(facts []stepmodel.FailureFact) string {
	var detail strings.Builder
	for _, fact := range facts {
		if fact.IsHoldEnding() {
			if fact.ExitCode != nil {
				detail.WriteString("\ncommand exited with code " + strconv.FormatInt(int64(*fact.ExitCode), 10))
			}
			outcome := cmp.Or(stepmodel.HoldEndOutcome(fact.Reason), stepmodel.HoldLossDetail(fact.Reason))
			detail.WriteString("\nhold ended: " + outcome)
			if stepmodel.HoldExpiryReason(fact.Reason) {
				detail.WriteString(" (" + fact.Reason + ")")
			}
			continue
		}
		detail.WriteString("\n" + fact.Kind)
		if fact.Reason != "" && (fact.Reason != "Error" || fact.ExitCode == nil) {
			detail.WriteString(" " + fact.Reason)
		}
		if fact.ExitCode != nil {
			detail.WriteString(" exit " + strconv.FormatInt(int64(*fact.ExitCode), 10))
		}
	}
	return detail.String()
}

// Native event reason strings are extensible prose. Only catalogue codes cross
// this boundary; unknown codes are omitted, never normalized or interpolated.
func scopedFailureFacts(captured []stepmodel.FailureFact) []stepmodel.FailureFact {
	var facts []stepmodel.FailureFact
	for _, fact := range captured[:min(64, len(captured))] {
		if fact.IsHoldEnding() {
			facts = append(facts, fact)
			continue
		}
		if fact.Kind != "Pod" && fact.Kind != "Workflow" {
			continue
		}
		switch fact.Reason {
		case "FailedCreate", "Failed", "FailedScheduling", "FailedMount", "FailedAttachVolume", "FailedBinding", "FailedSync", "FailedKillPod", "BackOff", "ErrImagePull", "ImagePullBackOff", "CrashLoopBackOff", "OOMKilled", "OOMKilling", "Evicted", "Error", "DeadlineExceeded", "PodInitializing", "ContainerCreating", "Unhealthy", "Killing":
		default:
			fact.Reason = ""
		}
		if fact.Reason == "" && fact.ExitCode == nil {
			continue
		}
		facts = append(facts, fact)
	}
	return facts
}

func projectNativeDetail(opaque string, diagnostic *stepmodel.NativeDiagnostic, finishedAt *time.Time) (string, *stepmodel.NativeDiagnostic) {
	if diagnostic == nil || !slices.Contains([]string{"workflow", "node", "pod"}, diagnostic.Source) {
		return "", nil
	}
	if diagnostic.Cause == "" {
		return "", &stepmodel.NativeDiagnostic{Source: diagnostic.Source}
	}
	if detail, copy, ok := nativeResourceDetail(diagnostic); ok {
		return detail, copy
	}
	if diagnostic.Cause == "node" || diagnostic.Cause == "node_deadline" {
		return schedulingNodeDetail(diagnostic, finishedAt)
	}
	if diagnostic.Cause == "deadline" && diagnostic.Source == "node" {
		return "Scheduling state unavailable", &stepmodel.NativeDiagnostic{Cause: diagnostic.Cause, Source: diagnostic.Source}
	}

	description := schedulingDescription(diagnostic.Cause)
	if description == "" {
		return "", nil
	}
	copy := &stepmodel.NativeDiagnostic{Cause: diagnostic.Cause, Source: diagnostic.Source}
	if diagnostic.TransitionAt != nil {
		copy.TransitionAt = new(*diagnostic.TransitionAt)
		description += "\nReported at " + diagnostic.TransitionAt.UTC().Format(time.RFC3339) + "."
	}
	return description, copy
}

func nativeConstraintDetail(detail string, copy *stepmodel.NativeDiagnostic, constraints []string) (string, *stepmodel.NativeDiagnostic) {
	if copy.Cause != "node" && copy.Cause != "node_deadline" {
		return detail, copy
	}
	for _, constraint := range constraints {
		if explanation := schedulingConstraint(constraint); explanation != "" && !slices.Contains(copy.Constraints, constraint) {
			copy.Constraints = append(copy.Constraints, constraint)
			detail += "\n" + explanation
		}
	}
	return detail, copy
}

func schedulingConstraint(constraint string) string {
	switch constraint {
	case "cpu":
		return "The scheduler reports insufficient CPU."
	case "memory":
		return "The scheduler reports insufficient memory."
	case "taint":
		return "The scheduler reports an untolerated taint."
	case "affinity":
		return "The scheduler reports an affinity constraint."
	case "volume":
		return "The scheduler reports a volume constraint."
	}
	return ""
}

func safeNativeReason(reason string) string {
	if strings.HasPrefix(reason, "waiting for sync limit ") || strings.HasPrefix(reason, "waiting for mutex ") {
		return "waiting for a lock"
	}
	if catalogueReason(reason) || stepmodel.ResourceWait(reason) || stepmodel.ResourceDeadline(reason) {
		return reason
	}
	if text, found := strings.CutPrefix(reason, "exited with code "); found {
		if code, err := strconv.ParseInt(text, 10, 32); err == nil {
			return "exited with code " + strconv.FormatInt(code, 10)
		}
	}
	return ""
}

func catalogueReason(reason string) bool {
	switch reason {
	case "", "waiting for a run slot", "waiting for a lock", "waiting for a node", "waiting for quota", "quota exceeded",
		"image pull failed", "starting containers", "node disk pressure", "node memory pressure", "node process pressure",
		stepmodel.ReasonHeld, stepmodel.ReasonHoldReleased, stepmodel.ReasonHoldExpired, stepmodel.ReasonResumedFailed,
		stepmodel.ReasonHoldUnfixed, stepmodel.ReasonWaitFailed, "waiting to start", "not reached", "step failed",
		"Pod refused by the cluster", "workflow was deleted",
		"native observation failed", "failed before starting", "out of memory", "step timed out", "source delivery failed",
		"secret delivery failed", "delivery evidence unavailable", "init container failed", "node shut down", "Pod disrupted",
		"Scratch volume full", "Platform volume full", "Container ephemeral storage limit", "Pod ephemeral storage limit",
		"Pod evicted", "stopped", "skipped by condition", "omitted", "unknown", "passed", "running", "queued", "failed", "cancelled":
		return true
	case reasonQueued, reasonRunning, reasonPassed, reasonFailed, reasonCancelled, reasonUnknown, reasonResumed,
		reasonAssistedRun, reasonPromotionUnavailable, reasonPromotionEvidenceInvalid:
		return true
	case stateport.ReasonRestart, stateport.ReasonBranchDeleted, stateport.ReasonAdmission, stateport.ReasonCreateRefused,
		stateport.ReasonRetentionRefused, stateport.ReasonRestartAbsent, stateport.ReasonWorkflowOwner, admissioncontract.CredentialWithheldReason, admissioncontract.CredentialUnverifiedReason:
		return true
	}
	return false
}
