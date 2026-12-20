package argojob_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	"sigs.k8s.io/yaml"
)

const explicitCommandsYAML = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
spec:
  entrypoint: checks
  templates:
  - name: checks
    dag:
      tasks:
      - {name: verify-immutability, template: verify-immutability}
      - {name: contract-copies, template: contract-copies}
      - {name: bash-tests, template: bash-tests}
      - {name: tfplan-test, template: tfplan-test}
      - {name: release-index, template: release-index}
      - {name: residue-lint, template: residue-lint}
  - name: verify-immutability
    container:
      image: example.test/shell:1
      command: [bash, -c]
      args: ['exit 7']
  - name: contract-copies
    container:
      image: example.test/tools:1
      command: [/usr/bin/env, bash, -c]
      args: ['exit 7']
  - name: bash-tests
    container:
      image: example.test/shell:1
      command: [/usr/bin/env]
      args: [bash, -euo, pipefail, -c, 'exit 7']
  - name: tfplan-test
    container:
      image: example.test/tools:1
      command: [/usr/bin/env, bash]
      args: [-c, 'exit 7']
  - name: release-index
    container:
      image: example.test/shell:1
      command: [/usr/bin/env, bash, -euo, pipefail, -c]
      args: ['exit 7']
  - name: residue-lint
    container:
      image: example.test/tools:1
      command: [/usr/bin/env, MODE=check, bash, -c]
      args: ['exit 7']
`

func explicitCommandWorkflow(t *testing.T) *wf.Workflow {
	t.Helper()
	var w wf.Workflow
	if err := yaml.UnmarshalStrict([]byte(explicitCommandsYAML), &w); err != nil {
		t.Fatal(err)
	}
	return &w
}

func prepareExplicitCommands(t *testing.T, w *wf.Workflow) admissioncontract.PreparedView {
	t.Helper()
	return prepareCommandAdmission(t, w, runtimeconfig.SecretDelivery{}).View()
}

func prepareCommandAdmission(t *testing.T, w *wf.Workflow, delivery runtimeconfig.SecretDelivery) *admissioncontract.PreparedAdmission {
	t.Helper()
	doc, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	sha, blob := strings.Repeat("a", 40), strings.Repeat("b", 40)
	r := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: "forge/org/repo", RunID: "command-run", Ref: "refs/heads/topic", ObjectSHA: sha, CommitSHA: sha, Trigger: model.TriggerBranch, SelectedFile: ".oberth/build.yaml", FileBlob: blob, Document: doc,
		SourceReceipt:   sourcecontract.Receipt{Version: 1, Revision: sourcecontract.Revision{Repository: "forge/org/repo", Commit: sha}, ObjectSHA: sha, File: ".oberth/build.yaml", Blob: blob, DocumentDigest: sourcecontract.Digest(doc)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: "ci", PipelineAccount: account(t, identityname.PipelineCI, "")}}
	e := newTestExecutor(t, argojob.Config{Accounts: fake.Accounts{Names: map[string]string{r.IdentityRequest.PipelineAccount: "uid"}}, SecretStore: delivery})
	p, err := argoworkflow.Prepare(t.Context(), r, argoworkflow.Policy{}, e.Hooks(nativebinding.Preparation{Repository: r.Repository, File: r.SelectedFile, Assist: true, HelperImage: "oberth.ci/helper:1"}))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAssistExplicitCommandShapesAreArmed(t *testing.T) {
	t.Parallel()
	w := explicitCommandWorkflow(t)
	view := prepareExplicitCommands(t, w)
	if len(view.Plan.Entries) != 6 {
		t.Fatal(view.Plan)
	}
	for _, entry := range view.Plan.Entries {
		original := slices.IndexFunc(w.Spec.Templates, func(leaf wf.Template) bool { return leaf.Name == entry.Template })
		armed := view.Workflow.Spec.Templates[original].Container
		want := append([]string{"/oberth-hold/bin/oberth-hold", "run", "--"}, w.Spec.Templates[original].Container.Command...)
		if !entry.HoldArmed || !entry.HoldEligible || entry.HoldRefusal != "" || !slices.Equal(armed.Command, want) || !slices.Equal(armed.Args, w.Spec.Templates[original].Container.Args) {
			t.Fatalf("%s: command=%q args=%q plan=%+v", entry.Name, armed.Command, armed.Args, entry)
		}
	}
}
