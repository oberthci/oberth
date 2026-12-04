package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

func TestHoldRefusesTracingCapabilitiesAcrossPod(t *testing.T) {
	for _, capability := range []core.Capability{"SYS_PTRACE", "sys_ptrace", "CAP_SYS_PTRACE", "cap_sys_ptrace", "ALL", "all", "CAP_ALL", "NET_ADMIN"} {
		for _, location := range []string{"main", "script", "sidecar", "init", "restartable init", "defaults"} {
			t.Run(string(capability)+"/"+location, func(t *testing.T) {
				w := simpleWorkflow()
				c := core.Container{Name: "observer", Image: "example.test/image:1", Command: []string{"true"}, SecurityContext: &core.SecurityContext{RunAsUser: new(int64(0)), Capabilities: &core.Capabilities{Add: []core.Capability{capability}}}}
				setHoldTracingCaps(w, c, location)
				entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
				if capability == "NET_ADMIN" {
					if !entry.HoldEligible {
						t.Fatal("unrelated capability refused", entry)
					}
				} else if entry.HoldEligible || entry.HoldRefusal != "can trace hold owner" {
					t.Fatal("tracing capability remained eligible", entry)
				}
			})
		}
	}
}

func setHoldTracingCaps(w *wf.Workflow, c core.Container, location string) {
	template := &w.Spec.Templates[0]
	switch location {
	case "main":
		template.Container.SecurityContext = c.SecurityContext
	case "script":
		template.Container = nil
		template.Script = &wf.ScriptTemplate{Container: c, Source: "exit 7"}
	case "sidecar":
		template.Sidecars = []wf.UserContainer{{Container: c}}
	case "init", "restartable init":
		if location == "restartable init" {
			c.RestartPolicy = new(core.ContainerRestartPolicyAlways)
		}
		template.InitContainers = []wf.UserContainer{{Container: c}}
	case "defaults":
		w.Spec.TemplateDefaults = &wf.Template{Container: &c}
	}
}
