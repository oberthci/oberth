package argoworkflow

import (
	"context"
	"fmt"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Inspect every admitted native carrier, including defaults and shared scopes.
// Accounts are replaced by assigned identities and verified by VerifyIdentities
// and TransformNative; authored account names are never authority for a probe.
func (g *graph) checkReferences(ctx context.Context, hooks admissioncontract.PrepareHooks) error {
	if err := g.checkSecretPresence(ctx); err != nil {
		return err
	}
	refs := nativeClassReferences(g.workflow.Spec, "spec")
	for _, name := range sortedKeys(g.objects) {
		refs = append(refs, nativeClassReferences(g.objects[name].Spec, "templates["+name+"].spec")...)
	}
	for _, n := range g.nodes {
		refs = appendClass(refs, "PriorityClass", n.template.PriorityClassName, n.path+".priorityClassName")
	}
	seen := map[string]error{}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if hooks.CheckReference == nil || hooks.OfflineValidation {
			g.refuse(ref.Path, "live")
			continue
		}
		key := ref.Kind + "/" + ref.Name
		err, read := seen[key]
		if !read {
			err = hooks.CheckReference(ctx, ref)
			seen[key] = err
		}
		if err == nil {
			continue
		}
		if failure := g.referenceFailure(ref, err); failure != nil {
			return failure
		}
	}
	return g.err()
}

func (g *graph) referenceFailure(ref admissioncontract.ClusterReference, err error) error {
	code := ""
	switch {
	case apierrors.IsNotFound(err):
		code = "object_missing"
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		code = "object_visibility"
	default:
		failure := publicerr.New(publicerr.Unavailable, "cluster object read failed", "Check the cluster API and read permissions, then submit again.", err)
		failure.Detail = ref.Path + ": " + ref.Kind + " " + ref.Name + ": " + err.Error()
		return failure
	}
	detail := ref.Kind + " " + ref.Name
	if code == "object_missing" {
		detail += " missing"
	}
	g.findings = append(g.findings, finding(ref.Path, code))
	g.details = append(g.details, detail)
	return nil
}

func nativeClassReferences(spec wf.WorkflowSpec, path string) []admissioncontract.ClusterReference {
	refs := appendClass(nil, "PriorityClass", spec.PodPriorityClassName, path+".podPriorityClassName")
	if spec.TemplateDefaults != nil {
		refs = appendClass(refs, "PriorityClass", spec.TemplateDefaults.PriorityClassName, path+".templateDefaults.priorityClassName")
	}
	for i, claim := range spec.VolumeClaimTemplates {
		if claim.Spec.StorageClassName != nil {
			refs = appendClass(refs, "StorageClass", *claim.Spec.StorageClassName, fmt.Sprintf("%s.volumeClaimTemplates[%d].spec.storageClassName", path, i))
		}
	}
	return refs
}

// Empty storageClassName opts out of dynamic provisioning; parameterized native
// classes are resolved by Argo and cannot be probed as literal object names.
func appendClass(refs []admissioncontract.ClusterReference, kind, name, path string) []admissioncontract.ClusterReference {
	if literal(name) {
		return append(refs, admissioncontract.ClusterReference{Kind: kind, Name: name, Path: path})
	}
	return refs
}
