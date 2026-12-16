//go:build linux

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func productionPatchDocument() string {
	return strings.Replace(patchChannelWorkflow, "entrypoint: build", "entrypoint: all", 1) + `    - name: all
      dag:
        tasks:
          - {name: secret, template: secret}
          - {name: build, template: build, dependencies: [secret]}
    - name: secret
      metadata:
        annotations: {oberth.ci/secret-paths: test/key}
      container:
        image: oberth.ci/test:1
        command: [oberth, secretstore, exec, --, 'true']
`
}

func productionPatchGrants(repo string) []admissioncontract.GrantEvidence {
	return []admissioncontract.GrantEvidence{{Repository: repo, File: ".oberth/build.yaml", Step: "secret", Kind: "secret", Path: "test/key", Revision: "1", State: admissioncontract.StateVerified}}
}

func productionRepairCommand() []string {
	return []string{"sh", "-c", "printf '%s\\n' '" + patchChannelCanary + "' > " + patchChannelPath}
}

func configureProductionPatch(t *testing.T, f deliveryFixture, cfg *argojob.Config, w *wf.Workflow) {
	t.Helper()
	r, err := f.o.c.store.Run(t.Context(), w.Annotations["oberth.ci/run-id"])
	if err != nil {
		t.Fatal(err)
	}
	checkProductionPatchScope(t, r, cfg)
	node := w.Status.Nodes["node"]
	node.Name = w.Name + ".build"
	node.BoundaryID = "root"
	w.Status.Nodes["node"] = node
	w.Status.Nodes["root"] = wf.NodeStatus{ID: "root", Name: w.Name, TemplateName: "all", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning, Children: []string{"secret-node", "node"}}
	w.Status.Nodes["secret-node"] = wf.NodeStatus{ID: "secret-node", Name: w.Name + ".secret", TemplateName: "secret", BoundaryID: "root", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded}
	pod := cfg.Pods.(*argofake.Pods).Object
	pod.Annotations["workflows.argoproj.io/node-name"] = node.Name
	recordProductionSecretStep(t, f, r.ID)
	configureProductionExec(cfg)
	native := newTestExecutor(t, *cfg)
	binding := recordedRunBinding(r)
	holds, err := native.Holds(t.Context(), binding)
	if err != nil || len(holds) != 1 {
		t.Fatal("production hold missing", err, holds)
	}
	result, err := native.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: binding, Hold: holds[0], Command: productionRepairCommand(), Timeout: time.Second, BeforeExec: func(context.Context) error { return nil }})
	if err != nil || result.ExitCode != 0 {
		t.Fatal("production hold exec refused", err)
	}
}

func TestPatchExportProductionSecretSiblingAfterEndRestartAndBranchDeletion(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "production")
	svc := f.service(t, true)
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal(err)
	}
	expected, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{patchChannelPath: {File: assistpatch.File{Data: []byte(patchChannelCanary + "\n")}}}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.o.c.store.Run(t.Context(), f.id)
	if err != nil || len(r.Assistance.Steps) != 1 {
		t.Fatal("repair did not survive", err)
	}
	own := apicontract.Caller{Actor: actor.Actor{Identity: r.Origin.Actor, AuthMethod: "cert", Scope: []string{reponame.PushOnlyScope, r.Repo}}}
	other := own
	other.Actor.Identity = "other-operator"
	if _, err := svc.PrepareRunPatch(t.Context(), other, apicontract.RunPatchArgs{ID: f.id}); err == nil {
		t.Fatal("push-only identity read another operator's patch")
	}
	for _, who := range []apicontract.Caller{patchKeepCaller(), own} {
		for _, step := range []string{"", r.Assistance.Steps[0]} {
			call, err := svc.PrepareRunPatch(t.Context(), who, apicontract.RunPatchArgs{ID: f.id, Step: step})
			if err != nil {
				t.Fatal("patch authorization refused", who.Actor.PushOnly(), err)
			}
			got, err := call(t.Context())
			if err != nil || got.Patch != string(expected.Patch) || got.SHA256 != expected.Metadata.Digest {
				t.Fatal("production repair export changed", step, err)
			}
		}
	}
}

func checkProductionPatchScope(t *testing.T, r stateport.Run, cfg *argojob.Config) {
	t.Helper()
	var secret, plain bool
	for _, entry := range r.Admission.Plan.Entries {
		if entry.Name == "secret" {
			secret = entry.SecretRoute
		}
		if entry.Name == "build" {
			plain = !entry.SecretRoute
		}
	}
	if !secret || !plain || len(r.Admission.Grants) != 1 || cfg.PatchSecrets != nil {
		t.Fatal("fixture lost production secret scope", secret, plain)
	}
}

func configureProductionExec(cfg *argojob.Config) {
	// Exercise the inspection boundary before resume captures its edit.
	transport := cfg.Pods.(*argofake.Pods).ExecFunc
	cfg.Pods.(*argofake.Pods).ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if len(q.Command) > 1 && q.Command[1] == "exec" {
			command := productionRepairCommand()
			if len(q.Command) < len(command) || !slices.Equal(q.Command[len(q.Command)-len(command):], command) {
				return fmt.Errorf("unexpected production repair command")
			}
			id := ""
			for i, arg := range q.Command {
				if arg == "--operation-id" && i+1 < len(q.Command) {
					id = q.Command[i+1]
				}
			}
			_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"generation\":1,\"operation_id\":%q,\"code\":0}\n", id)
			return err
		}
		return transport(ctx, q)
	}
}

func recordProductionSecretStep(t *testing.T, f deliveryFixture, id string) {
	t.Helper()
	seq, err := f.o.c.store.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: id, Nodes: 1})
	if err != nil {
		t.Fatal(err)
	}
	err = f.o.c.store.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: id, Sequence: seq, Nodes: []stateport.Node{{NodeID: "secret-node", Path: "secret", Template: "secret", Attempt: 1, Status: stepmodel.StepPassed, Credential: new(true), Exit: new(0)}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.o.c.store.CompleteEvidence(t.Context(), stateport.Action{}, stateport.EvidenceCompletion{RunID: id, Sequence: seq}); err != nil {
		t.Fatal(err)
	}
}
