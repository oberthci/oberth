package argojob

import (
	"context"
	"encoding/json"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	"slices"
)

// Every physical Pod must complete a verified source delivery or identity init
// before main can run. Their durable receipts retain even an
// execution the native observer missed. Cache observations alone cannot prove
// that the first Pod was observed rather than an already-created replacement.
func podContinuity(in projectionInput, n wf.NodeStatus, p *core.Pod) bool {
	if !podProofAvailable(in, n, p) {
		return false
	}
	delivered := false
	for _, r := range in.infrastructure {
		if !matchesDeliveryNode(r, in, n) || r.Kind != continuityKind(nodeTemplate(in.w, n, admissioncontract.MaxNestingDepth)) {
			continue
		}
		if r.Uncertain || r.PodUID != string(p.UID) || r.PodRestarts != 0 {
			return false
		}
		delivered = delivered || r.Delivered
	}
	return delivered
}

func podProofAvailable(in projectionInput, n wf.NodeStatus, p *core.Pod) bool {
	if !in.assistArmed || in.deliveryEvidenceUnavailable || in.w.Status.OffloadNodeStatusVersion != "" || p == nil || n.FailedPodRestarts != 0 {
		return false
	}
	template := nodeTemplate(in.w, n, admissioncontract.MaxNestingDepth)
	return continuityKind(template) != ""
}

func continuityKind(t *wf.Template) string {
	if t == nil {
		return ""
	}
	if slices.ContainsFunc(t.Inputs.Artifacts, func(a wf.Artifact) bool { return !a.Optional && a.Plugin != nil && a.Plugin.Name == "oberth" }) {
		return "source"
	}
	if slices.ContainsFunc(t.InitContainers, func(c wf.UserContainer) bool {
		return c.Name == "oberth-pod-evidence" && slices.Equal(c.Command, []string{"oberth", "internal-pod-evidence"}) && len(c.Args) == 0
	}) {
		return "pod"
	}
	return ""
}

// Reuse source delivery's Pod-bound identity and durable receipt without fetching
// an archive for a template that does not consume source. Unarmed siblings also
// need continuity when any step in the run is armed.
func appendPodEvidence(w *wf.Workflow, t *wf.Template, p nativebinding.Preparation, d runtimeconfig.SecretDelivery) error {
	if !t.IsLeaf() || continuityKind(t) == "source" || d.BrokerAddress == "" {
		return nil
	}
	// Argo resolves user-init mounts before PodSpecPatch. Workflow volumes are
	// lookup-only here; template volumes would duplicate Argo's executor token.
	if !slices.ContainsFunc(w.Spec.Volumes, func(v core.Volume) bool { return v.Name == "exec-sa-token" }) {
		var patch core.PodSpec
		if err := json.Unmarshal([]byte(executorTokenPatch), &patch); err != nil {
			return err
		}
		w.Spec.Volumes = append(w.Spec.Volumes, patch.Volumes...)
	}
	init := core.Container{
		Name: "oberth-pod-evidence", Image: p.HelperImage, Command: []string{"oberth", "internal-pod-evidence"},
		Env:             []core.EnvVar{{Name: "OBERTH_SOURCE_ENDPOINT", Value: d.BrokerAddress}, {Name: "OBERTH_SOURCE_SERVER_NAME", Value: d.BrokerServerName}, {Name: "OBERTH_SOURCE_CA_PEM", Value: d.BrokerCAPEM}},
		VolumeMounts:    []core.VolumeMount{{Name: "exec-sa-token", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount", ReadOnly: true}},
		SecurityContext: helperSecurityContext(),
	}
	if main := holdMain(t); main != nil && len(main.Command) > 0 && main.Command[0] == holdBinary {
		init.Env = append(init.Env, core.EnvVar{Name: "OBERTH_ASSIST_STATE", Value: "1"})
		init.VolumeMounts = append(init.VolumeMounts, core.VolumeMount{Name: "oberth-hold-timing", MountPath: sourcecontract.HoldTimingDirectory})
	}
	t.InitContainers = append(t.InitContainers, wf.UserContainer{Container: init, MirrorVolumeMounts: new(false)})
	return nil
}

func armedPlan(plan admissioncontract.Plan) bool {
	return slices.ContainsFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.HoldArmed })
}

// Continuity is derived from this observation, after every retained node has
// joined it. Historical native facts survive; historical positive proof does not.
func refreshPodContinuity(nodes []stateport.Node, in projectionInput) {
	for i := range nodes {
		node := &nodes[i]
		node.PodContinuity = false
		if in.w == nil {
			continue
		}
		status, present := in.w.Status.Nodes[node.NodeID]
		if !present {
			continue
		}
		pod := boundPod(in.w, status, in.pods)
		if pod == nil || node.PodUID != string(pod.UID) || node.Path != in.paths[node.NodeID].name {
			continue
		}
		node.PodContinuity = podContinuity(in, status, pod)
	}
}

// A frozen verdict does not freeze proof. Retry delivery needs no new native
// read, but without current native inputs its continuity decision is unknown.
func (e *Executor) finishContinuity(ctx context.Context, t *tracking, final Observation, w *wf.Workflow) Observation {
	final.Nodes = slices.Clone(final.Nodes)
	in := projectionInput{assistArmed: true, runID: t.binding.RunID, w: w, deliveryEvidenceUnavailable: true}
	if w != nil {
		in.paths = indexPaths(w)
		in.pods = e.config.Cache.Pods(w.Name)
	}
	if e.config.Infrastructure != nil {
		var err error
		in.infrastructure, err = e.config.Infrastructure.Deliveries(ctx, t.binding.RunID)
		in.deliveryEvidenceUnavailable = err != nil
	}
	refreshPodContinuity(final.Nodes, in)
	return final
}
