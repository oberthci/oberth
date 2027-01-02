package admissioncontract

import (
	"strings"

	"github.com/oberthci/oberth/internal/model"
)

// AssistEnabled is the single release gate for admission, resume and installer RBAC.
const AssistEnabled = true

// HoldRefusal identifies why a template cannot be armed for assistance.
type HoldRefusal string

const HoldAuthorCommit HoldRefusal = "author: needs a commit"

const (
	CredentialWithheldReason   = "credential withheld: not default branch"
	CredentialUnverifiedReason = "credential withheld: default unverified"
	CredentialUnverifiedRemedy = "Check the forge connection and default branch, then request a rerun."
)

type Plan struct {
	Notify  model.ScheduleNotify `json:"schedule_notify,omitzero"`
	Entries []PlanEntry          `json:"entries"`
	Exact   bool                 `json:"exact"`
}

// StepSelector keeps native paths for nested calls and names an executable root
// by its admitted name. The root's durable path remains empty.
func (p Plan) StepSelector(path string) string {
	if path != "" {
		return path
	}
	for _, entry := range p.Entries {
		if entry.Path == path {
			return entry.Name
		}
	}
	return path
}

// OutcomeParameter names the only output selected for the schedule.
func (p Plan) OutcomeParameter(path string) string {
	if p.Notify.Step != "" && p.StepSelector(path) == p.Notify.Step {
		return p.Notify.Parameter
	}
	return ""
}

// StepPath resolves a public selector without changing the admitted identity.
func (p Plan) StepPath(selector string) string {
	for _, entry := range p.Entries {
		if p.StepSelector(entry.Path) == selector {
			return entry.Path
		}
	}
	return selector
}

// WithheldReason is the first admitted credential withholding qualification.
func (p Plan) WithheldReason() string {
	for _, entry := range p.Entries {
		if entry.CredentialReason != "" {
			return entry.CredentialReason
		}
	}
	return ""
}

type PlanEntry struct {
	Path     string `json:"plan_path"`
	Name     string `json:"name"`
	Template string `json:"-"`
	// SourceScope is "main", "none", or empty when unresolved or predating scope recording.
	SourceScope      string      `json:"source_scope,omitempty"`
	FanOut           bool        `json:"fan_out,omitempty"`
	Dynamic          bool        `json:"dynamic"`
	ParallelGroup    int         `json:"parallel_group,omitempty"`
	CredentialIntent bool        `json:"credential_intent"`
	CredentialReason string      `json:"credential_reason,omitempty"`
	SecretRoute      bool        `json:"secret_route,omitempty"`
	ReportParameter  string      `json:"report_parameter,omitempty"`
	OutputParameters bool        `json:"output_parameters,omitempty"`
	ResultConsumed   bool        `json:"result_consumed,omitempty"`
	HoldPatchOnly    HoldRefusal `json:"hold_patch_only,omitempty"`
	HoldArmed        bool        `json:"hold_armed,omitempty"`
	HoldEligible     bool        `json:"hold_eligible,omitempty"`
	HoldRefusal      HoldRefusal `json:"hold_refusal,omitempty"`
}

// UnarmedReason qualifies an admitted step without replacing its native outcome.
func (e PlanEntry) UnarmedReason() string {
	if e.HoldArmed {
		return ""
	}
	if e.HoldRefusal == "" {
		return "not armed: reason unavailable"
	}
	reason := "not armed: " + string(e.HoldRefusal)
	if len([]rune(reason)) > 40 && strings.HasPrefix(string(e.HoldRefusal), "input ") {
		// Keep the actionable artifact diagnosis in compact views. The sealed plan
		// retains the complete input name when it cannot fit the reason budget.
		if _, detail, ok := strings.Cut(string(e.HoldRefusal), ": "); ok {
			reason = "not armed: input: " + detail
		}
	}
	if len([]rune(reason)) > 40 {
		return "not armed: ineligible template"
	}
	return reason
}

// PatchOnlyNotice describes the restricted access recorded in the sealed plan.
func (e PlanEntry) PatchOnlyNotice() string {
	if e.HoldPatchOnly == "" {
		return ""
	}
	return "armed: patch-only (" + string(e.HoldPatchOnly) + ")"
}
