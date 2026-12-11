package argojob

import (
	"strconv"
	"time"

	"github.com/oberthci/oberth/pkg/argoworkflow"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const defaultHoldTTL = 30 * time.Minute
const defaultHoldNoticeTTL = 5 * time.Minute

func armHold(t *wf.Template, w *wf.Workflow, p nativebinding.Preparation, entry admissioncontract.PlanEntry) error {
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
	return wrapHold(t, p)
}
func wrapHold(t *wf.Template, p nativebinding.Preparation) error {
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
	// The helper must survive the command deadline to offer a bounded fix window.
	if t.ActiveDeadlineSeconds != nil {
		main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_DEADLINE_SECONDS", Value: t.ActiveDeadlineSeconds.String()})
		t.ActiveDeadlineSeconds = nil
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
	main.VolumeMounts = append(main.VolumeMounts, core.VolumeMount{Name: "oberth-hold-bin", MountPath: "/oberth-hold/bin", ReadOnly: true}, core.VolumeMount{Name: "oberth-hold-state", MountPath: holdState})
	for _, input := range t.Inputs.Artifacts {
		if input.Path == "/work/src" {
			main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_SOURCE", Value: "1"})
			main.Env = canonicalHoldEnv(main.Env, core.EnvVar{Name: "OBERTH_HOLD_EXCLUDES", Value: argoworkflow.HoldOutputExcludes(t, main)})
			t.PodSpecPatch = `{"initContainers":[{"name":"init-artifact-oberth","env":[{"name":"OBERTH_ASSIST_STATE","value":"1"}],"volumeMounts":[{"name":"oberth-hold-state","mountPath":"/oberth-hold/state"}]}]}`
			break
		}
	}
	main.ReadinessProbe = &core.Probe{ProbeHandler: core.ProbeHandler{Exec: &core.ExecAction{Command: []string{holdBinary, "status", "--probe"}}}, PeriodSeconds: 5, TimeoutSeconds: 2, SuccessThreshold: 1, FailureThreshold: 1}
	t.Volumes = append(t.Volumes, core.Volume{Name: "oberth-hold-bin", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}}, core.Volume{Name: "oberth-hold-state", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{Medium: core.StorageMediumMemory, SizeLimit: new(resource.MustParse("1Mi"))}}})
	t.InitContainers = append(t.InitContainers, wf.UserContainer{Container: core.Container{Name: "oberth-hold-install", Image: p.HelperImage, Command: []string{"oberth", "internal-hold", "install", "--to", "/oberth-hold/bin"}, VolumeMounts: []core.VolumeMount{{Name: "oberth-hold-bin", MountPath: "/oberth-hold/bin"}}, SecurityContext: helperSecurityContext()}})
	return configureHoldInputs(t, main)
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

// Materialize only this default before armed leaves move it into the helper.
// Otherwise Argo would merge it back and kill the helper at command expiry.
func materializeHoldDeadlines(w *wf.Workflow) error {
	if w.Spec.TemplateDefaults == nil || w.Spec.TemplateDefaults.ActiveDeadlineSeconds == nil {
		return nil
	}
	deadline := *w.Spec.TemplateDefaults.ActiveDeadlineSeconds
	if err := eachTemplate(w, func(t *wf.Template, _ string) error {
		if t.ActiveDeadlineSeconds == nil {
			t.ActiveDeadlineSeconds = new(deadline)
		}
		return nil
	}); err != nil {
		return err
	}
	w.Spec.TemplateDefaults.ActiveDeadlineSeconds = nil
	return nil
}
