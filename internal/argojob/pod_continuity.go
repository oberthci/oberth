package argojob

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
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

// Refresh proof from the current observation after merging retained nodes.
func refreshPodContinuity(nodes []stateport.Node, in projectionInput) {
	for i := range nodes {
		node := &nodes[i]
		node.PodContinuity = false
		node.BeforeFinalHoldAttempt = false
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
		if node.PodContinuity && node.Status == stepmodel.StepFailed && status.FailedOrError() {
			node.BeforeFinalHoldAttempt = beforeFinalHoldAttempt(in.w, status, pod, in.paths[node.NodeID].order)
		}
	}
}

func beforeFinalHoldAttempt(w *wf.Workflow, n wf.NodeStatus, pod *core.Pod, order []int) bool {
	if len(order) == 0 || n.NodeFlag == nil || !n.NodeFlag.Retried {
		return false
	}
	attempt, limit := holdRetryDeclaration(w, n)
	last, err := strconv.Atoi(limit)
	ordinal := order[len(order)-1]
	if attempt != "{{retries}}" || err != nil || ordinal < 0 || ordinal >= last {
		return false
	}
	index := slices.IndexFunc(pod.Spec.Containers, func(c core.Container) bool { return c.Name == "main" })
	if index < 0 {
		return false
	}
	main := &pod.Spec.Containers[index]
	values := armedEnvironment(main)
	return podHoldCommand(main.Command) && values != nil &&
		values["OBERTH_HOLD_ATTEMPT"].Value == strconv.Itoa(ordinal) && values["OBERTH_HOLD_LIMIT"].Value == limit
}

func podHoldCommand(command []string) bool {
	if len(command) < 2 || command[0] != common.VarRunArgoPath+"/argoexec" || command[1] != "emissary" {
		return wrappedHoldCommand(command)
	}
	delimiter := slices.Index(command, "--")
	return delimiter >= 0 && wrappedHoldCommand(command[delimiter+1:])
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
