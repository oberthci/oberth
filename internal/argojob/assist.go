package argojob

import (
	"context"
	"encoding/json"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const defaultHoldTTL = 30 * time.Minute
const defaultHoldNoticeTTL = 5 * time.Minute

func armHold(ctx context.Context, leaf nativeLeaf, p nativebinding.Preparation, entry admissioncontract.PlanEntry) error {
	t, w := leaf.template, leaf.workflow
	if !p.Assist || !entry.HoldEligible {
		return nil
	}
	effective, err := defaults.Template(w.Spec.TemplateDefaults, t)
	if err != nil {
		return err
	}
	*t = *effective
	if t.RetryStrategy == nil && w.Spec.RetryStrategy != nil {
		t.RetryStrategy = w.Spec.RetryStrategy.DeepCopy()
	}
	if entry.HoldPatchOnly != "" {
		main := holdMain(t)
		main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_PATCH_ONLY", Value: "1"})
	}
	return wrapHold(ctx, leaf, p)
}
func wrapHold(ctx context.Context, leaf nativeLeaf, p nativebinding.Preparation) error {
	t := leaf.template
	main := holdMain(t)
	if main == nil {
		return nil
	}
	p = holdDefaults(p)
	if !holdConfigured(p) {
		return limited()
	}
	attempt, limit, reason := argoworkflow.HoldRetryControl(t.RetryStrategy)
	if reason != "" {
		return limited()
	}
	if err := configureHoldDeadline(t, main, p); err != nil {
		return err
	}
	main.Command = append([]string{holdBinary, "run", "--"}, main.Command...)
	addHoldResultOutput(t)
	values := []core.EnvVar{
		{Name: "OBERTH_HOLD_ATTEMPT", Value: attempt},
		{Name: "OBERTH_HOLD_LIMIT", Value: limit},
		{Name: "OBERTH_HOLD_NOTICE_TTL", Value: strconv.FormatInt(int64(p.HoldNoticeTTL/time.Second), 10)},
		{Name: "OBERTH_HOLD_TTL", Value: strconv.FormatInt(int64(p.HoldTTL/time.Second), 10)},
		{Name: "OBERTH_HOLD_POD_UID", ValueFrom: &core.EnvVarSource{FieldRef: &core.ObjectFieldSelector{FieldPath: "metadata.uid"}}},
		{Name: "OBERTH_HOLD_PROTOCOL", Value: "3"},
	}
	for _, v := range values {
		main.Env = canonicalHoldEnv(main.Env, v)
	}
	main.VolumeMounts = append(main.VolumeMounts, core.VolumeMount{Name: "oberth-hold-bin", MountPath: "/oberth-hold/bin", ReadOnly: true}, core.VolumeMount{Name: "oberth-hold-state", MountPath: holdState}, core.VolumeMount{Name: "oberth-hold-timing", MountPath: sourcecontract.HoldTimingDirectory, ReadOnly: true})
	if err := configureHoldTiming(ctx, leaf); err != nil {
		return err
	}
	main.ReadinessProbe = &core.Probe{ProbeHandler: core.ProbeHandler{Exec: &core.ExecAction{Command: []string{holdBinary, "status", "--probe"}}}, PeriodSeconds: 5, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 1}
	t.Volumes = append(t.Volumes, core.Volume{Name: "oberth-hold-bin", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}, core.Volume{Name: "oberth-hold-state", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{Medium: core.StorageMediumMemory, SizeLimit: new(resource.MustParse("1Mi"))}}})
	t.Volumes = append(t.Volumes, core.Volume{Name: "oberth-hold-timing", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{Medium: core.StorageMediumMemory, SizeLimit: new(resource.MustParse("1Mi"))}}})
	t.InitContainers = append(t.InitContainers, wf.UserContainer{Container: core.Container{Name: "oberth-hold-install", Image: p.HelperImage, Command: []string{"oberth", "internal-hold", "install", "--to", "/oberth-hold/bin"}, VolumeMounts: []core.VolumeMount{{Name: "oberth-hold-bin", MountPath: "/oberth-hold/bin"}}, SecurityContext: helperSecurityContext()}})
	return configureHoldInputs(t, main)
}
func configureHoldTiming(ctx context.Context, leaf nativeLeaf) error {
	t := leaf.template
	inventory, err := holdLiteralLocations(ctx, leaf)
	if err != nil {
		return err
	}
	authoredInit := t.InitContainers
	if len(authoredInit) > 0 && authoredInit[0].Name == secretHelperInstallerName {
		authoredInit = authoredInit[1:]
	}
	for _, containers := range [][]wf.UserContainer{authoredInit, t.Sidecars} {
		for i := range containers {
			if containers[i].MirrorVolumeMounts != nil && *containers[i].MirrorVolumeMounts {
				continue
			}
			containers[i].VolumeMounts = append(containers[i].VolumeMounts, core.VolumeMount{Name: "oberth-hold-timing", MountPath: sourcecontract.HoldTimingDirectory, ReadOnly: true})
		}
	}
	// Native executors mirror main mounts writable; timing is only input.
	patch := core.PodSpec{Containers: []core.Container{{Name: "wait", VolumeMounts: []core.VolumeMount{{Name: "oberth-hold-timing", MountPath: "/mainctrfs" + sourcecontract.HoldTimingDirectory, ReadOnly: true}}}}}
	inventoryLeaf := leaf
	inventoryLeaf.template = inventory
	plugins := holdNativePlugins(ctx, inventoryLeaf)
	for _, plugin := range plugins {
		patch.Containers = append(patch.Containers, core.Container{Name: plugin.VolumeMount().Name, VolumeMounts: patch.Containers[0].VolumeMounts})
	}
	configureHoldSourceTiming(t, &patch)
	raw, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	t.PodSpecPatch = string(raw)
	return nil
}

func holdNativePlugins(ctx context.Context, leaf nativeLeaf) []wf.ArtifactPluginName {
	plugins := leaf.template.Outputs.Artifacts.GetPluginNames(logging.WithLogger(ctx, retryLogger{}), nil, wf.IncludeLogs, holdArchiveLocation(leaf))
	slices.Sort(plugins)
	return plugins
}

func configureHoldSourceTiming(t *wf.Template, patch *core.PodSpec) {
	main := holdMain(t)
	for _, input := range t.Inputs.Artifacts {
		if input.Path == "/work/src" {
			main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_SOURCE", Value: "1"})
			main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_EXCLUDES", Value: argoworkflow.HoldOutputExcludes(t, main)})
		}
	}
	if continuityKind(t) == "source" {
		patch.InitContainers = []core.Container{{Name: "init-artifact-oberth", Env: []core.EnvVar{{Name: "OBERTH_ASSIST_STATE", Value: "1"}}, VolumeMounts: []core.VolumeMount{{Name: "oberth-hold-state", MountPath: holdState}, {Name: "oberth-hold-timing", MountPath: sourcecontract.HoldTimingDirectory}}}}
	}
}

func configureHoldDeadline(t *wf.Template, main *core.Container, p nativebinding.Preparation) error {
	if t.ActiveDeadlineSeconds == nil {
		return nil
	}
	budget, err := holdCommandTimeout(t.ActiveDeadlineSeconds.String())
	window := min(p.HoldNoticeTTL+p.HoldTTL, admissioncontract.MaxHoldTTL)
	seconds := int64(budget/time.Second) + int64(window/time.Second)
	if err != nil || budget <= 0 || seconds > math.MaxInt32 {
		return limited()
	}
	main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_DEADLINE_SECONDS", Value: t.ActiveDeadlineSeconds.String()})
	t.ActiveDeadlineSeconds = new(intstr.FromInt32(int32(seconds)))
	return nil
}
func holdDefaults(p nativebinding.Preparation) nativebinding.Preparation {
	if p.HoldTTL == 0 {
		p.HoldTTL = defaultHoldTTL
	}
	if p.HoldNoticeTTL == 0 {
		p.HoldNoticeTTL = defaultHoldNoticeTTL
	}
	return p
}
func holdConfigured(p nativebinding.Preparation) bool {
	return p.HoldNoticeTTL%time.Second == 0 && admissioncontract.ValidHoldTTL(int64(p.HoldNoticeTTL/time.Second)) && p.HelperImage != "" && p.HoldTTL%time.Second == 0 && admissioncontract.ValidHoldTTL(int64(p.HoldTTL/time.Second))
}
func canonicalHoldEnv(env []core.EnvVar, value core.EnvVar) []core.EnvVar {
	out := env[:0]
	for _, v := range env {
		if v.Name != value.Name {
			out = append(out, v)
		}
	}
	return append(out, value)
}
func holdMain(t *wf.Template) *core.Container {
	if t.Container != nil {
		return t.Container
	}
	if t.Script != nil {
		return &t.Script.Container
	}
	return nil
}

// The installed controller has no default artifact repository. Its native
// archive fallback replaces an incomplete location when logs or artifacts need it.
func holdArchiveLocation(leaf nativeLeaf) *wf.ArtifactLocation {
	t := leaf.template
	archive := t.ArchiveLocation
	if archive.HasLocation() {
		return archive
	}
	logs := false
	if leaf.workflow != nil && leaf.workflow.Spec.ArchiveLogs != nil {
		logs = *leaf.workflow.Spec.ArchiveLogs
	}
	if archive != nil && archive.ArchiveLogs != nil {
		logs = *archive.ArchiveLogs
	}
	if logs {
		return nil
	}
	for _, artifacts := range []wf.Artifacts{t.Inputs.Artifacts, t.Outputs.Artifacts} {
		for _, artifact := range artifacts {
			if !artifact.HasLocation() {
				return nil
			}
		}
	}
	return archive
}
