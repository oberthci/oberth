package argojob

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (e *Executor) decideChild(ctx context.Context, p *admissioncontract.PreparedAdmission, repositoryID int64) (*admissioncontract.PreparedAdmission, string, error) {
	v := p.View()
	if !slices.ContainsFunc(v.Grants, func(g admissioncontract.GrantEvidence) bool { return g.DefaultBranchOnly }) {
		return p, "", nil
	}
	if v.Workflow.Spec.Suspend == nil || !*v.Workflow.Spec.Suspend || e.config.PrepareChild == nil {
		return nil, "", childError(publicerr.Unavailable, childAdmissionPending, nil)
	}
	fresh, err := e.config.PrepareChild(ctx, v, repositoryID)
	if err != nil {
		return nil, "", err
	}
	decision := fresh.View()
	w := v.Workflow.DeepCopy()
	w.Spec = *decision.Workflow.Spec.DeepCopy()
	p, err = decision.ScheduledChild(w)
	return p, v.SpecDigest, err
}

// Acceptance precedes this atomic native handoff. A crash leaves the child
// suspended with ordinary principals; the next notice repairs the same UID.
func (e *Executor) armChild(ctx context.Context, r stateport.Run, child *childObservation) error {
	w, err := e.config.Workflows.Get(ctx, r.ID, meta.GetOptions{})
	if err != nil {
		return nativeFailure(err)
	}
	if err := child.verify(e.config.Children, w); err != nil {
		return err
	}
	digest, err := admissioncontract.ChildSpecDigest(w.Spec, child.shutdown)
	if err != nil || digest == child.proof.Run.SpecSHA256 {
		return err
	}
	spec := r.Admission.Workflow.Spec.DeepCopy()
	spec.Shutdown = w.Spec.Shutdown
	body, err := json.Marshal([]map[string]any{{"op": "test", "path": "/metadata/uid", "value": string(w.UID)}, {"op": "test", "path": "/metadata/resourceVersion", "value": w.ResourceVersion}, {"op": "replace", "path": "/spec", "value": spec}})
	if err != nil {
		return err
	}
	_, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
	return err
}
