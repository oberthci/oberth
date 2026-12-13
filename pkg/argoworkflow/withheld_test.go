package argoworkflow

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
)

func withheldGrant(step, path string) admissioncontract.GrantEvidence {
	g := clusterGrant(step, "secret", path)
	g.State, g.WithheldReason = admissioncontract.StateUnknown, admissioncontract.CredentialWithheldReason
	return g
}

func TestWithheldCredentialsAdmitWithoutDelivery(t *testing.T) {
	t.Run("withheld_only", func(t *testing.T) { assertWithheldCredentials(t, false, admissioncontract.CredentialWithheldReason) })
	t.Run("mixed", func(t *testing.T) { assertWithheldCredentials(t, true, admissioncontract.CredentialWithheldReason) })
}

func TestUnverifiedCredentialsAdmitWithoutDelivery(t *testing.T) {
	t.Run("withheld_only", func(t *testing.T) { assertWithheldCredentials(t, false, admissioncontract.CredentialUnverifiedReason) })
	t.Run("mixed", func(t *testing.T) { assertWithheldCredentials(t, true, admissioncontract.CredentialUnverifiedReason) })
}

func assertWithheldCredentials(t *testing.T, mixed bool, reason string) {
	t.Helper()
	r := secretSelectionRequest(t, "public/withheld")
	r.Grants = []admissioncontract.GrantEvidence{withheldGrant("main", "public/withheld"), clusterGrant("*", "secret", "public/withheld")}
	if mixed {
		r = secretSelectionRequest(t, "public/withheld,public/delivered")
		r.Grants = []admissioncontract.GrantEvidence{withheldGrant("main", "public/withheld"), clusterGrant("main", "secret", "public/delivered")}
	}
	r.Grants[0].WithheldReason = reason
	hooks := identityHooks()
	if mixed {
		hooks.LoginAudience = "login"
	}
	var input admissioncontract.TransformInput
	hooks.TransformNative = func(_ context.Context, _ *wf.Workflow, in admissioncontract.TransformInput) error {
		input = in
		return nil
	}
	prepared, err := Prepare(t.Context(), r, Policy{SecretPresent: fixtureSecretPresent}, hooks)
	if err != nil || prepared == nil {
		t.Fatal("withheld credential refused admission", err)
	}
	checkWithheldInput(t, input, mixed)
	view := prepared.View()
	if len(view.Plan.Entries) != 1 || view.Plan.Entries[0].CredentialReason != reason || !view.Plan.Entries[0].CredentialIntent {
		t.Fatal("plan lost withheld reason or declaration intent", view.Plan)
	}
	if view.Grants[0].WithheldReason != reason {
		t.Fatal("audit evidence lost withheld reason", view.Grants)
	}
}

func checkWithheldInput(t *testing.T, input admissioncontract.TransformInput, mixed bool) {
	t.Helper()
	want := 0
	if mixed {
		want = 1
	}
	if len(input.SecretGrants["main"]) != want {
		t.Fatal("withheld path reached native delivery", input.SecretGrants)
	}
	if mixed && input.SecretGrants["main"][0].Path != "public/delivered" {
		t.Fatal("wrong path delivered", input.SecretGrants)
	}
	if !mixed && input.CredentialSteps["main"] != "" {
		t.Fatal("withheld path retained a credential account", input.CredentialSteps)
	}
}

func TestWithheldApprovalDoesNotApproveMissingDeclarations(t *testing.T) {
	r := secretSelectionRequest(t, "public/withheld,public/missing")
	r.Grants = []admissioncontract.GrantEvidence{withheldGrant("main", "public/withheld")}
	hooks := identityHooks()
	hooks.LoginAudience = "login"
	if prepared, err := Prepare(t.Context(), r, Policy{SecretPresent: fixtureSecretPresent}, hooks); err == nil || prepared != nil {
		t.Fatal("missing approval was treated as withheld", err)
	}
}

func TestWithheldProjectedIdentityHasNoToken(t *testing.T) {
	for _, item := range []struct {
		name   string
		inline bool
	}{{"root", false}, {"inline", true}} {
		t.Run(item.name, func(t *testing.T) { assertWithheldIdentity(t, item.inline, admissioncontract.CredentialWithheldReason) })
	}
}

func TestUnverifiedProjectedIdentityHasNoToken(t *testing.T) {
	t.Run("root", func(t *testing.T) { assertWithheldIdentity(t, false, admissioncontract.CredentialUnverifiedReason) })
	t.Run("inline", func(t *testing.T) { assertWithheldIdentity(t, true, admissioncontract.CredentialUnverifiedReason) })
}

func assertWithheldIdentity(t *testing.T, inline bool, reason string) {
	t.Helper()
	w := simpleWorkflow()
	template := &w.Spec.Templates[0]
	template.Volumes = []core.Volume{{Name: "identity", VolumeSource: core.VolumeSource{Projected: &core.ProjectedVolumeSource{Sources: []core.VolumeProjection{{ServiceAccountToken: &core.ServiceAccountTokenProjection{Audience: "publisher", Path: "identity", ExpirationSeconds: new(int64(600))}}}}}}}
	template.Container.VolumeMounts = []core.VolumeMount{{Name: "identity", MountPath: "/run/identity", ReadOnly: true}}
	step := "main"
	if inline {
		leaf := template.DeepCopy()
		leaf.Name = ""
		*template = wf.Template{Name: "main", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "leaf", Inline: leaf}}}}}
		step = "*"
	}
	r := requestFor(t, w)
	g := withheldGrant(step, "identity")
	g.Kind, g.Audience = "identity", "publisher"
	g.WithheldReason = reason
	r.Grants = []admissioncontract.GrantEvidence{g}
	prepared, err := Prepare(t.Context(), r, Policy{SecretPresent: fixtureSecretPresent}, identityHooks())
	if err != nil || prepared == nil {
		t.Fatal("withheld identity refused admission", err)
	}
	v := prepared.View()
	raw, err := json.Marshal(v.Workflow)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"serviceAccountToken"`)) || v.Plan.Entries[0].CredentialReason != reason || !v.Plan.Entries[0].CredentialIntent {
		t.Fatal("withheld identity still projects a token or lost its reason", v.Plan)
	}
}

func TestUnusedWithheldGrantDoesNotMarkOtherPaths(t *testing.T) {
	r := secretSelectionRequest(t, "public/delivered")
	r.Grants = []admissioncontract.GrantEvidence{clusterGrant("main", "secret", "public/delivered"), withheldGrant("main", "public/unused")}
	hooks := identityHooks()
	hooks.LoginAudience = "login"
	prepared, err := Prepare(t.Context(), r, Policy{SecretPresent: fixtureSecretPresent}, hooks)
	if err != nil || prepared == nil {
		t.Fatal("unused conditional grant refused the file", err)
	}
	if prepared.View().Plan.Entries[0].CredentialReason != "" {
		t.Fatal("unused grant marked another credential as withheld")
	}
}

func TestWithheldReasonStaysWithItsDynamicTemplate(t *testing.T) {
	w := twoSecretSteps()
	w.Spec.Templates[0].DAG.Tasks[1].WithParam = "{{workflow.parameters.items}}"
	r := requestFor(t, w)
	r.Grants = []admissioncontract.GrantEvidence{withheldGrant("sign", "team/signing"), clusterGrant("push", "secret", "team/registry")}
	plan, err := plannedSteps(t.Context(), w, r, Policy{SecretPresent: fixtureSecretPresent})
	if err != nil || len(plan.Entries) != 2 {
		t.Fatal("dynamic plan could not be read", plan, err)
	}
	if plan.Entries[0].CredentialReason != admissioncontract.CredentialWithheldReason || plan.Entries[1].CredentialReason != "" {
		t.Fatal("withholding reason reached an unconditioned dynamic step", plan)
	}
}
