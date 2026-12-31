package argoworkflow

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

// eligibleHoldPlan makes each authored decision once, before native injections.
func (g *graph) eligibleHoldPlan(assist bool) admissioncontract.Plan {
	g.holdOrigins = g.holdArtifactOrigins()
	omitted := map[*call]bool{}
	plan := g.planWithOmissions(omitted)
	uses := g.holdInvocationRefusals(plan, omitted)
	resultConsumed := assist && g.consumesResult()
	unsupportedGlobals := g.unsupportedHoldGlobals()
	for i := range plan.Entries {
		e := &plan.Entries[i]
		e.ResultConsumed = resultConsumed
		if n := g.byKey[e.Template]; n != nil {
			e.SecretRoute = e.CredentialIntent || g.holdInputSecret(n) || g.holdSecretIntent(n)
			e.OutputParameters = len(n.template.Outputs.Parameters) > 0
		}
		e.HoldRefusal = admissioncontract.HoldRefusal(uses[e.Template])
		if n := g.byKey[e.Template]; n != nil && n.template.Metadata.Annotations[RepairAnnotation] == "commit" {
			e.HoldRefusal = admissioncontract.HoldAuthorCommit
		}
		if e.HoldRefusal == "" {
			e.HoldRefusal = g.holdRefusal(*e)
		}
		if (e.HoldRefusal == "" || e.HoldRefusal == holdUnknownOrigin) && unsupportedGlobals {
			e.HoldRefusal = "has unsupported globals"
		}
		g.allowPatchOnly(e, unsupportedGlobals)

		e.HoldEligible = e.HoldRefusal == ""
	}
	return plan
}

func (g *graph) holdSecretIntent(n *node) bool {
	t := n.template
	return g.nodeUsesCredentials(n) || holdReadsSecret(t, g.workflow.Spec.Volumes) || holdResourceSecret(t)
}

var holdTemplateTag = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

func (g *graph) holdRefusal(e admissioncontract.PlanEntry) admissioncontract.HoldRefusal {
	return g.holdModeRefusal(e, false)
}

func (g *graph) allowPatchOnly(e *admissioncontract.PlanEntry, globals bool) {
	if e.HoldRefusal != "reads a secret" && e.HoldRefusal != "shared storage" {
		return
	}
	reason := e.HoldRefusal
	e.HoldRefusal = g.holdModeRefusal(*e, true)
	if globals {
		e.HoldRefusal = "has unsupported globals"
	}
	if e.HoldRefusal == "" {
		e.HoldPatchOnly = reason
	}
}

func (g *graph) holdModeRefusal(e admissioncontract.PlanEntry, patchOnly bool) admissioncontract.HoldRefusal {
	n := g.byKey[e.Template]
	if n == nil {
		return "eligibility unresolved"
	}
	t := n.template
	if !patchOnly && (e.CredentialIntent || holdReadsSecret(t, g.workflow.Spec.Volumes)) {
		return "reads a secret"
	}
	if holdNamespaceCollision(t) {
		return "uses helper namespace"
	}
	if reason := g.holdAccessRefusal(n, e, patchOnly); reason != "" {
		return reason
	}
	if holdCanTraceOwner(t) {
		return "can trace hold owner"
	}
	if holdSourceOutputsUnresolved(t) {
		return "has unresolved output paths"
	}
	if reason := holdShapeRefusal(t); reason != "" {
		return admissioncontract.HoldRefusal(reason)
	}
	r := t.RetryStrategy
	if r == nil {
		r = g.workflow.Spec.RetryStrategy
	}
	return admissioncontract.HoldRefusal(holdRetryRefusal(r))
}

func (g *graph) holdAccessRefusal(n *node, e admissioncontract.PlanEntry, patchOnly bool) admissioncontract.HoldRefusal {
	reason := g.holdArtifactRefusal(n)
	if reason != "" && (!patchOnly || reason != "shared storage") {
		return reason
	}
	if !patchOnly {
		return g.holdRuntimeRefusal(n, e.ResultConsumed)
	}
	if e.SourceScope != "none" {
		if reason := holdSourcePatchRefusal(n.template); reason != "" {
			return reason
		}
	}
	if e.ResultConsumed {
		return "consumes outputs.result"
	}
	reason = g.holdRuntimeRefusal(n, false)
	if reason == holdSecretProducer && g.holdSecretIntent(n) {
		return ""
	}
	return reason
}

func holdSourcePatchRefusal(t *wf.Template) admissioncontract.HoldRefusal {
	for _, c := range containers(t) {
		if !c.main {
			continue
		}
		if holdCanRemount(c.container.SecurityContext) {
			return "can remount source"
		}
		for _, m := range c.container.VolumeMounts {
			if overlaps(m.MountPath, "/work/src") {
				return "source overlaps a volume"
			}
		}
	}
	return ""
}

func holdCanTraceOwner(t *wf.Template) bool {
	for _, c := range containers(t) {
		s := c.container.SecurityContext
		if s == nil || s.Capabilities == nil {
			continue
		}
		for _, capability := range s.Capabilities.Add {
			name := strings.TrimPrefix(strings.ToUpper(string(capability)), "CAP_")
			if name == "SYS_PTRACE" || name == "ALL" {
				return true
			}
		}
	}
	return false
}

func (g *graph) holdRuntimeRefusal(n *node, resultConsumed bool) admissioncontract.HoldRefusal {
	reason := g.holdOrigins[slot{n, "use"}]
	if reason != "" && reason != "origin unknown" {
		return holdSecretProducer
	}
	if resultConsumed {
		return "consumes outputs.result"
	}
	if reason == "origin unknown" {
		return holdUnknownOrigin
	}
	return ""
}
func holdShapeRefusal(t *wf.Template) string {
	var main *core.Container
	if t.Container != nil {
		main = t.Container
	} else if t.Script != nil {
		main = &t.Script.Container
	}
	if main == nil {
		return "not a container or script"
	}
	if len(main.Command) == 0 || main.Command[0] == "" || strings.Contains(main.Command[0], "{{") {
		return "no explicit command"
	}
	if t.Daemon != nil && *t.Daemon {
		return "is a daemon"
	}
	if reason := holdProbeRefusal(main); reason != "" {
		return reason
	}
	// Argo resolves parameters per invocation, after the helper would need its budget.
	if t.ActiveDeadlineSeconds != nil && holdTemplateTag.MatchString(t.ActiveDeadlineSeconds.String()) {
		return "has unresolved step limit"
	}
	return ""
}
func holdProbeRefusal(main *core.Container) string {
	if main.ReadinessProbe != nil || main.StartupProbe != nil || main.LivenessProbe != nil {
		return "has authored probes"
	}
	if main.RestartPolicy != nil || len(main.RestartPolicyRules) > 0 {
		return "has container restart policy"
	}
	return ""
}
func holdRetryRefusal(r *wf.RetryStrategy) string {
	_, _, reason := HoldRetryControl(r)
	return reason
}

// HoldRetryControl declares the helper's native attempt and final failure limit.
// OnError never replays a failed main command, regardless of its error budget.
func HoldRetryControl(r *wf.RetryStrategy) (attempt, limit, refusal string) {
	if r == nil {
		return "0", "0", ""
	}
	switch r.RetryPolicyActual() {
	case wf.RetryPolicyOnError:
		return "0", "0", ""
	case wf.RetryPolicyAlways, wf.RetryPolicyOnFailure, wf.RetryPolicyOnTransientError:
	default:
		return "", "", holdRetryUnsupported
	}
	if !holdMayReplay(r) {
		return "0", "0", ""
	}
	if r.Expression != "" && strings.TrimSpace(r.Expression) != "true" {
		return "", "", "has retry expression"
	}
	if r.Backoff != nil && r.Backoff.MaxDuration != "" {
		return "", "", "has retry max duration"
	}
	value := holdRetryLimit(r.Limit)
	if value == "" {
		return "", "", "has unresolved retry limit"
	}
	return "{{retries}}", value, ""
}

func holdRetryLimit(limit *intstr.IntOrString) string {
	if limit == nil || (limit.Type != intstr.Int && limit.Type != intstr.String) {
		return ""
	}
	value := limit.String()
	count, err := strconv.ParseInt(value, 10, 32)
	// The native controller compares int32(child count) to the limit.
	if err != nil || count < 0 || count == 1<<31-1 || strconv.FormatInt(count, 10) != value {
		return ""
	}
	return value
}

func holdMayReplay(r *wf.RetryStrategy) bool {
	if r == nil || strings.TrimSpace(r.Expression) == "false" {
		return false
	}
	if r.Limit == nil {
		return true
	}
	// Only canonical zero proves no replay; numeric parsing can overflow to zero.
	return (r.Limit.Type != intstr.Int || r.Limit.IntVal != 0) &&
		(r.Limit.Type != intstr.String || r.Limit.StrVal != "0")
}

func holdReadsSecret(t *wf.Template, shared []core.Volume) bool {
	if holdArtifactSecrets(t) {
		return true
	}
	mounted := map[string]bool{}
	for _, c := range containers(t) {
		if secretEnvironment(c.container) {
			return true
		}
		for _, m := range c.container.VolumeMounts {
			mounted[m.Name] = true
		}
	}
	for _, v := range append(slices.Clone(shared), t.Volumes...) {
		if mounted[v.Name] && holdSecretVolume(v) {
			return true
		}
	}
	return false
}
func secretEnvironment(c *core.Container) bool {
	return slices.ContainsFunc(c.Env, func(e core.EnvVar) bool { return e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil }) || slices.ContainsFunc(c.EnvFrom, func(e core.EnvFromSource) bool { return e.SecretRef != nil })
}
func holdSecretVolume(v core.Volume) bool {
	if v.Secret != nil {
		return true
	}
	return v.Projected != nil && slices.ContainsFunc(v.Projected.Sources, func(p core.VolumeProjection) bool { return p.Secret != nil || p.ServiceAccountToken != nil })
}
func frozenHoldPlan(observed, authored admissioncontract.Plan) admissioncontract.Plan {
	entries := make(map[string]admissioncontract.PlanEntry, len(authored.Entries))
	for _, e := range authored.Entries {
		entries[e.Path] = e
	}
	for i := range observed.Entries {
		frozen := entries[observed.Entries[i].Path]
		observed.Entries[i].CredentialReason = frozen.CredentialReason
		if frozen.CredentialReason != "" {
			observed.Entries[i].CredentialIntent = frozen.CredentialIntent
		}
		observed.Entries[i].SecretRoute, observed.Entries[i].OutputParameters = frozen.SecretRoute, frozen.OutputParameters
		observed.Entries[i].ReportParameter = frozen.ReportParameter
		observed.Entries[i].ResultConsumed = frozen.ResultConsumed
		observed.Entries[i].HoldArmed = frozen.HoldArmed
		observed.Entries[i].HoldPatchOnly = frozen.HoldPatchOnly
		observed.Entries[i].HoldEligible, observed.Entries[i].HoldRefusal = frozen.HoldEligible, frozen.HoldRefusal
	}
	return observed
}

func holdNamespaceCollision(t *wf.Template) bool {
	for _, c := range containers(t) {
		for _, e := range c.container.Env {
			if strings.HasPrefix(e.Name, "OBERTH_HOLD_") {
				return true
			}
		}
		for _, m := range c.container.VolumeMounts {
			if holdHelperPath(m.MountPath) {
				return true
			}
		}
		for _, d := range c.container.VolumeDevices {
			if holdHelperPath(d.DevicePath) {
				return true
			}
		}
	}
	return false
}

func holdHelperPath(value string) bool {
	return overlaps(value, "/oberth-hold") || overlaps(value, sourcecontract.HoldTimingDirectory)
}
