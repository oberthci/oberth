package argoworkflow

import (
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func deliveredGrants(grants []admissioncontract.GrantEvidence) []admissioncontract.GrantEvidence {
	return slices.DeleteFunc(slices.Clone(grants), func(g admissioncontract.GrantEvidence) bool {
		return g.State != admissioncontract.StateVerified || g.WithheldReason != ""
	})
}

// A delivered condition takes its own principal even when an ordinary wildcard
// also matches. Otherwise an independently approved grant may still deliver.
func (g *graph) identityGrant(n *node, audience string) admissioncontract.GrantEvidence {
	var selected admissioncontract.GrantEvidence
	for _, grant := range g.request.Grants {
		if !g.grantApplies(n, grant) || !evidenceMatches(grant, "identity", audience, audience) {
			continue
		}
		if grant.State == admissioncontract.StateVerified {
			if grant.DefaultBranchOnly {
				return grant
			}
			selected = grant
		} else if selected.State != admissioncontract.StateVerified {
			selected = grant
		}
	}
	return selected
}

func (g *graph) credentialReason(n *node) string {
	if slices.ContainsFunc(g.secretGrants[n.key], func(v admissioncontract.GrantEvidence) bool { return v.WithheldReason != "" }) {
		return admissioncontract.CredentialWithheldReason
	}
	for _, v := range n.template.Volumes {
		if projectionAudience(v) != "" && g.identityGrant(n, projectionAudience(v)).WithheldReason != "" {
			return admissioncontract.CredentialWithheldReason
		}
	}
	return ""
}

func (g *graph) nodeReceivesCredentials(n *node) bool {
	if len(deliveredGrants(g.secretGrants[n.key])) > 0 {
		return true
	}
	for _, v := range n.template.Volumes {
		if projectionAudience(v) != "" && g.identityGrant(n, projectionAudience(v)).State == admissioncontract.StateVerified {
			return true
		}
	}
	return false
}

func (g *graph) nodeReceivesConditionedCredential(n *node) bool {
	for _, grant := range deliveredGrants(g.secretGrants[n.key]) {
		if grant.DefaultBranchOnly {
			return true
		}
	}
	for _, v := range n.template.Volumes {
		grant := g.identityGrant(n, projectionAudience(v))
		if grant.State == admissioncontract.StateVerified && grant.DefaultBranchOnly {
			return true
		}
	}
	return false
}

// Withheld projections keep the authored read-only mount as an empty directory.
// The authenticated token and its audience never enter the submitted Pod.
func (g *graph) withholdIdentities() {
	for i := range g.workflow.Spec.Templates {
		g.withholdTemplateIdentities(&g.workflow.Spec.Templates[i], false)
	}
}

func (g *graph) withholdTemplateIdentities(t *wf.Template, inline bool) {
	n := &node{template: t}
	if inline {
		n.inlineDepth = 1
	}
	for i, v := range t.Volumes {
		if projectionAudience(v) != "" && g.identityGrant(n, projectionAudience(v)).WithheldReason != "" {
			t.Volumes[i].VolumeSource = core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{Medium: core.StorageMediumMemory}}
		}
	}
	for _, group := range t.Steps {
		for _, step := range group.Steps {
			if step.Inline != nil {
				g.withholdTemplateIdentities(step.Inline, true)
			}
		}
	}
	if t.DAG == nil {
		return
	}
	for _, task := range t.DAG.Tasks {
		if task.Inline != nil {
			g.withholdTemplateIdentities(task.Inline, true)
		}
	}
}

func projectionAudience(v core.Volume) string {
	if v.Projected == nil || len(v.Projected.Sources) != 1 || v.Projected.Sources[0].ServiceAccountToken == nil {
		return ""
	}
	return v.Projected.Sources[0].ServiceAccountToken.Audience
}
