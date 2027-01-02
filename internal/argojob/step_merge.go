package argojob

import (
	"cmp"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
)

func alignStepReason(step *stepmodel.RunStep) {
	switch step.Status {
	case stepmodel.StepUnknown:
		step.DisplayReason = reasonUnknown
	case stepmodel.StepRunning:
		if !stepmodel.NativeWait(step.DisplayReason) {
			step.DisplayReason = reasonRunning
		}
	}
}

func mergeRows(rows []projected, previous []stepmodel.RunStep, plan admissioncontract.Plan, raw []stateport.Node) []projected {
	byPath := map[string]int{}
	nodes := map[string]map[string]stateport.Node{}
	for i, r := range rows {
		byPath[r.step.Path] = i
	}
	for _, n := range raw {
		if nodes[n.Path] == nil {
			nodes[n.Path] = map[string]stateport.Node{}
		}
		nodes[n.Path][n.NodeID] = n
	}
	for _, old := range previous {
		if i, ok := byPath[old.Path]; ok {
			rows[i] = mergeStep(rows[i], old, nodes[old.Path])
		} else if !expandedPlaceholder(old, plan, rows) {
			rows = append(rows, projected{step: old.Clone()})
		}
	}
	for i := range raw {
		raw[i].Message = nodes[raw[i].Path][raw[i].NodeID].Message
	}
	return rows
}
func expandedPlaceholder(old stepmodel.RunStep, plan admissioncontract.Plan, rows []projected) bool {
	if old.AttemptCount != 0 {
		return false
	}
	return slices.ContainsFunc(plan.Entries, func(p admissioncontract.PlanEntry) bool {
		return p.Dynamic && old.Path == p.Path && slices.ContainsFunc(rows, func(r projected) bool {
			return r.step.Path != p.Path && underPath(r.step.Path, p.Path)
		})
	})
}
func mergeStep(row projected, old stepmodel.RunStep, raw map[string]stateport.Node) projected {
	current := row.step
	old = old.Clone()
	attempts := mergeAttempts(current, old, raw)
	latest := latestNode(attempts)
	if usePreviousStep(attempts, current, old) {
		row.step = old
	} else if sameLatestAttempt(attempts, old.Attempts) {
		retainNativeDetail(current, old, raw)
		if row.step.ScheduleOutcome == "" {
			row.step.ScheduleOutcome = old.ScheduleOutcome
		}
		if row.step.Report == nil {
			row.step.Report = old.Report
		}
		row = mergeCurrentDiagnosis(row, old)
	}
	if current.StartedAt == nil || old.StartedAt != nil && old.StartedAt.Before(*current.StartedAt) {
		row.step.StartedAt = old.StartedAt
	}
	row.step.Attempts, row.step.AttemptCount, row.step.Logs = attempts, len(attempts), mergeStepLogs(current, old, latest)
	if unobservedFreshAttempt(attempts, current, old) {
		row.step.Detail, row.step.DisplayReason, row.step.FailureClass = "", "", ""
		row.step.Diagnostic, row.step.FinishedAt, row.step.Report = nil, nil, nil
		row.step.ScheduleOutcome = ""
	}
	if len(attempts) > 0 {
		row.step.Status = attempts[len(attempts)-1].Status
		if n, ok := raw[latest]; ok && n.FinishedAt != nil {
			row.step.FinishedAt = n.FinishedAt
		}
	}
	return row
}

// The durable native evidence and the retained step describe the same diagnosis.
func retainNativeDetail(current, old stepmodel.RunStep, raw map[string]stateport.Node) {
	latest := latestNode(current.Attempts)
	if n, ok := raw[latest]; ok && keepDiagnosis(old, current) {
		n.Message = mergeDiagnosis(projected{step: current}, old).step.Detail
		raw[latest] = n
	}
}

// A retained diagnosis keeps its source across late native snapshots.
func mergeStepLogs(current, old stepmodel.RunStep, latest string) []stepmodel.LogSelector {
	logs := current.Logs
	if sameLatestAttempt(current.Attempts, old.Attempts) && keepDiagnosis(old, current) {
		logs = slices.DeleteFunc(slices.Clone(logs), func(hint stepmodel.LogSelector) bool { return hint.NodeID == latest })
	}
	return mergeLogs(logs, old.Logs)
}

func mergeCurrentDiagnosis(row projected, old stepmodel.RunStep) projected {
	if old.Status == stepmodel.StepRunning && (row.step.Status == stepmodel.StepPending || row.step.Status == stepmodel.StepQueued) {
		row.step.DisplayReason, row.step.Detail = old.DisplayReason, old.Detail
		row.step.Diagnostic = old.Diagnostic.Clone()
		return row
	}
	return mergeDiagnosis(row, old)
}
func mergeDiagnosis(row projected, old stepmodel.RunStep) projected {
	if keepDiagnosis(old, row.step) {
		current := row.step.Diagnostic
		row.step.DisplayReason, row.step.FailureClass = old.DisplayReason, old.FailureClass
		row.step.Detail = old.Detail
		row.step.Diagnostic = old.Diagnostic.Clone()
		if current != nil && row.step.Diagnostic != nil {
			evidence := failureEvidence{facts: row.step.Diagnostic.FailureFacts}
			for _, fact := range current.FailureFacts {
				if fact.IsHoldEnding() {
					evidence.fact(fact)
					row.step.Detail = heldFailureDetail(row.step.Detail, fact)
				}
			}
			row.step.Diagnostic.FailureFacts = evidence.facts
		}
	}
	// A step that passed since an unfinished observation keeps none of that
	// observation's waiting detail, such as PodInitializing. A step without an
	// attempt keeps none either: its detail described a wait that is over.
	if len(row.step.Attempts) > 0 && (row.step.Status != stepmodel.StepPassed || terminalStep(old.Status)) {
		row.step.Detail = cmp.Or(row.step.Detail, old.Detail)
	}
	row.step.Name = cmp.Or(row.step.Name, old.Name)
	row.step.FinishedAt = cmp.Or(row.step.FinishedAt, old.FinishedAt)
	return row
}

func keepDiagnosis(old, current stepmodel.RunStep) bool {
	// A delivery diagnosis is recomputed from the exact physical Pod receipt.
	// Replacement, superseding success and newer native outcomes cannot inherit it.
	if deliveryDiagnosisReplaced(old, current) {
		return false
	}
	if !terminalStep(old.Status) {
		return false
	}
	if retainEviction(old, current) {
		return true
	}
	// A terminal node can arrive while its Pod still shows startup. An observed
	// command exit supersedes that provisional diagnosis for the same attempt.
	if current.HasAuthoredExit() && startupDiagnosis(old) {
		return false
	}
	// Keep the command receipt through collection, but let a later typed native
	// cause explain the container's death instead of freezing its command exit.
	if oldHold, currentHold := holdCommandFailure(old), holdCommandFailure(current); oldHold || currentHold {
		return keepHoldDiagnosis(old, current, oldHold)
	}
	return mergeStatus(old.Status, current.Status) != current.Status ||
		staleStartupAfterExit(old, current) ||
		slices.Contains([]string{reasonFailed, reasonUnknown, reasonStopped}, current.DisplayReason) ||
		!slices.Contains([]stepmodel.FailureClass{"", stepmodel.FailureUnknown}, old.FailureClass) && strings.HasPrefix(current.DisplayReason, "exited with code ")
}

func keepHoldDiagnosis(old, current stepmodel.RunStep, oldHold bool) bool {
	if old.FailureClass == stepmodel.FailureInfrastructure || current.FailureClass == stepmodel.FailureInfrastructure {
		return current.FailureClass != stepmodel.FailureInfrastructure
	}
	if old.FailureClass != stepmodel.FailureDeadline && failureCause(old.DisplayReason) != "" && failureCause(current.DisplayReason) == "" {
		return true
	}
	return oldHold && (old.Diagnostic.Cause != "" || current.Diagnostic == nil || current.Diagnostic.Cause == "")
}

func holdCommandFailure(step stepmodel.RunStep) bool {
	return heldCommandFact(step, nil) != nil
}

// Match the same Pod even when a retry reuses the node ID. Before evidence
// capture, a late termination may have only the previously saved receipt.
func heldCommandFact(step stepmodel.RunStep, previous []stepmodel.RunStep) *stepmodel.FailureFact {
	d := step.Diagnostic
	if step.FailureClass != stepmodel.FailureAuthor || d == nil || d.NativeUID == "" {
		return nil
	}
	facts := d.FailureFacts
	if len(facts) == 0 && len(previous) != 0 {
		facts = previousFailureEvidence(previous, step.Path, latestNode(step.Attempts), d.WorkflowUID).facts
	}
	for i := range facts {
		if facts[i].IsHoldEnding() && facts[i].UID == d.NativeUID {
			return &facts[i]
		}
	}
	return nil
}

func staleStartupAfterExit(old, current stepmodel.RunStep) bool {
	return old.HasAuthoredExit() && startupDiagnosis(current)
}

func startupDiagnosis(step stepmodel.RunStep) bool {
	return stepmodel.NativeWait(step.DisplayReason) || step.DisplayReason == reasonBeforeStart
}

func deliveryDiagnosisReplaced(old, current stepmodel.RunStep) bool {
	return old.FailureClass == stepmodel.FailureInfrastructure && (old.DisplayReason == reasonSource || old.DisplayReason == reasonSecret) && current.FailureClass != "" && current.FailureClass != stepmodel.FailureInfrastructure
}

// Eviction evidence survives a node-only exit or a cleared Pod message for the
// same native attempt. mergeStep separates newer retries before this decision.
func retainEviction(old, current stepmodel.RunStep) bool {
	if old.Diagnostic == nil || current.Diagnostic == nil {
		return false
	}
	if current.Diagnostic.Source == "node" {
		return old.DisplayReason == reasonEvicted
	}
	return current.Diagnostic.Cause == "eviction_other" && (old.Diagnostic.ResourceLimit != "" || pressureCause(old.DisplayReason) != "")
}

func usePreviousStep(attempts []stepmodel.StepAttempt, current, old stepmodel.RunStep) bool {
	return !sameLatestAttempt(attempts, current.Attempts) && sameLatestAttempt(attempts, old.Attempts) || len(attempts) == 0 && terminalStep(old.Status)
}
func unobservedFreshAttempt(attempts []stepmodel.StepAttempt, current, old stepmodel.RunStep) bool {
	return len(attempts) > 0 && !sameLatestAttempt(attempts, old.Attempts) && !sameLatestAttempt(attempts, current.Attempts)
}
