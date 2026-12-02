package argojob_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// Render the shipped defaults rather than duplicating their retention policy in
// an authored Workflow. Prepare applies and seals this exact snapshot.
func renderedWorkflowDefaults(t *testing.T) runtimeconfig.WorkflowDefaultsSnapshot {
	t.Helper()
	ch, err := loader.Load("../../charts/oberth")
	compositionOK(t, err)
	compositionOK(t, chartutil.ProcessDependencies(ch, nil))
	values, err := chartutil.ToRenderValues(ch, nil, chartutil.ReleaseOptions{Name: "oberth", Namespace: "oberth", IsInstall: true}, chartutil.DefaultCapabilities)
	compositionOK(t, err)
	rendered, err := engine.Render(ch, values)
	compositionOK(t, err)
	var cm core.ConfigMap
	compositionOK(t, yaml.Unmarshal([]byte(strings.Split(rendered["oberth/templates/controller.yaml"], "\n---")[0]), &cm))
	raw, err := yaml.YAMLToJSON([]byte(cm.Data["workflowDefaults"]))
	compositionOK(t, err)
	canonical, err := sourcecontract.CanonicalJSON(json.RawMessage(raw))
	compositionOK(t, err)
	return runtimeconfig.WorkflowDefaultsSnapshot{WorkflowDefaults: canonical, Digest: sourcecontract.Digest(canonical)}
}

func TestChartDefaultsAllowFailedAndErroredResume(t *testing.T) {
	for _, phase := range []wf.WorkflowPhase{wf.WorkflowFailed, wf.WorkflowError} {
		t.Run(string(phase), func(t *testing.T) {
			defaults := renderedWorkflowDefaults(t)
			in := resumeFixture(t, resumeDAG, defaults)
			in.Workflow.Status.Phase = phase
			if ttl := in.Sealed.Workflow.Spec.TTLStrategy; ttl == nil || ttl.SecondsAfterCompletion == nil || *ttl.SecondsAfterCompletion != 86400 || ttl.SecondsAfterSuccess == nil || *ttl.SecondsAfterSuccess != 300 {
				t.Fatal("chart defaults were not sealed through applyDefaults", ttl)
			}
			// The run has been failed for an hour, and still has the full
			// safety margin until 23 hours after completion.
			_, err := argojob.PlanResume(t.Context(), in)
			compositionOK(t, err)
			in.Now = in.Workflow.Status.FinishedAt.Add(23*time.Hour + time.Second)
			if _, err = argojob.PlanResume(t.Context(), in); refusalReason(t, err) != argojob.ReasonResumeWindow {
				t.Fatal("resume ignored its safety margin", err)
			}
			// Removal control: restore the former chart completion TTL and
			// admit it again, so the short TTL passes through applyDefaults too.
			var base wf.Workflow
			compositionOK(t, json.Unmarshal(defaults.WorkflowDefaults, &base))
			base.Spec.TTLStrategy.SecondsAfterCompletion = new(int32(300))
			raw, err := json.Marshal(base)
			compositionOK(t, err)
			canonical, err := sourcecontract.CanonicalJSON(json.RawMessage(raw))
			compositionOK(t, err)
			defaults.WorkflowDefaults = canonical
			defaults.Digest = sourcecontract.Digest(canonical)
			in = resumeFixture(t, resumeDAG, defaults)
			in.Workflow.Status.Phase = phase
			in.Workflow.Status.FinishedAt = meta.NewTime(in.Now.Add(-time.Minute))
			if _, err = argojob.PlanResume(t.Context(), in); refusalReason(t, err) != argojob.ReasonResumeWindow {
				t.Fatal("former chart TTL allowed resume", err)
			}
		})
	}
}
