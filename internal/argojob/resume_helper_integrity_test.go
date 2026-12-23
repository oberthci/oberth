package argojob_test

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
)

func TestResumeSecretHelperImageUpgradeKeepsExecution(t *testing.T) {
	for _, kind := range []string{"container", "script", "container-set", "init", "defaults", "inline"} {
		t.Run(kind, func(t *testing.T) {
			w, grant := secretHelperWorkflow(kind), selectedGrant()
			if kind == "inline" {
				grant.Step = "*"
			}
			old, err := prepareSelectedSecrets(t, w, []admissioncontract.GrantEvidence{grant}, argoworkflow.Policy{})
			compositionOK(t, err)
			fresh, err := prepareSelectedSecretImage(t, w, []admissioncontract.GrantEvidence{grant}, secretPreparation{image: "example.test/helper@sha256:" + strings.Repeat("a", 64)})
			compositionOK(t, err)
			path := "spec.templates[1].initContainers[0].image"
			if kind == "inline" {
				path = "spec.templates[0].dag.tasks[0].inline.initContainers[0].image"
			}
			t.Log("upgrade changes", path, "(oberth-secret-install)")
			if path := argoworkflow.ExecutionDifference(old.View(), fresh.View()); path != "" {
				t.Fatal("server helper image changed execution", path)
			}
		})
	}
}

func TestResumeLiveHelperImageChangeStillRefused(t *testing.T) {
	for _, name := range []string{"oberth-hold-install", "oberth-pod-evidence", "oberth-secret-install"} {
		t.Run(name, func(t *testing.T) {
			in := resumeFixture(t, resumeDAG)
			init := wf.UserContainer{Container: core.Container{Name: name, Image: "sealed:1"}}
			in.Sealed.Workflow.Spec.Templates[1].InitContainers = []wf.UserContainer{init}
			in.Workflow.Spec.Templates[1].InitContainers = []wf.UserContainer{init}
			in.Workflow.Spec.Templates[1].InitContainers[0].Image = "tampered:1"
			_, err := argojob.PlanResume(t.Context(), in)
			const detail = "live spec differs: spec.templates[1].initContainers[0].image"
			if err == nil || refusalReason(t, err) != argojob.ReasonResumeChanged || publicerr.Classify(err).Detail != detail {
				t.Fatal("live helper mutation was not refused with its field", err)
			}
		})
	}
}
