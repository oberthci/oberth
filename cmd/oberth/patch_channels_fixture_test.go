package main

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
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
	"github.com/oberthci/oberth/internal/identityname"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/pkg/argoworkflow"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const patchChannelCanary = "PATCH-CHANNEL-CANARY-e9cf573bc4c64b68"
const patchChannelPath = "private-edit-e9cf573b.txt"

const patchChannelWorkflow = `apiVersion: argoproj.io/v1alpha1
kind: Workflow
metadata: {generateName: patch-}
spec:
  entrypoint: build
  templates:
    - name: build
      inputs:
        artifacts:
          - name: source
            path: /work/src
            mode: 0755
            plugin:
              name: oberth
              key: '{{workflow.parameters.oberth-source}}'
              configuration: '{"version":1,"kind":"main"}'
      container:
        image: oberth.ci/test:1
        workingDir: /work/src
        command: [sh, -c, 'false']
`

type patchChannelFixture struct {
	deliveryFixture
	native  *argojob.Executor
	service *service.Service
	caller  apicontract.Caller
}

type patchChannelAuthority struct{}

func (patchChannelAuthority) Current(_ context.Context, a actor.Actor) (actor.Actor, error) {
	return a, nil
}
func (patchChannelAuthority) KeyPolicy(context.Context, actor.Actor) (service.KeyPolicy, error) {
	return service.KeyPolicy{}, nil
}

func newPatchChannelFixture(t *testing.T, diagnostics io.Writer, secretError error) *patchChannelFixture {
	t.Helper()
	f := newDeliveryFixture(t)
	db := f.o.c.store
	a := actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}
	config, workflow := preparePatchChannel(t, f, diagnostics)
	configurePatchChannels(t, &config, workflow, f.o.c.clock.Now)

	if secretError != nil {
		config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) { return nil, secretError }
	}
	native := newTestExecutor(t, config)
	o := f.o
	svc, err := service.New(t.Context(), service.Config{Publications: db, Promotions: db, MovingGit: o.cache,
		HoldStore: db, Holds: heldRuns{native}, Runs: db, Authority: patchChannelAuthority{}, Catalog: db, Events: db,
		Git: o, Source: serviceSource{o.wiring, "refs/heads/main"}, Exec: o, Starter: o.wiring, Logs: serverLogs{o},
		Now: o.c.clock.Now, NewID: func() string { return "patch-op" }, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) }, OnError: func(err error) { t.Error(err) }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := svc.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	f.run, err = db.Run(t.Context(), "abcdef1234567890abcdef1234567890")
	if err != nil {
		t.Fatal(err)
	}
	return &patchChannelFixture{deliveryFixture: f, native: native, service: svc, caller: apicontract.Caller{Actor: a}}
}

func preparePatchChannel(t *testing.T, f deliveryFixture, diagnostics io.Writer) (argojob.Config, *wf.Workflow) {
	t.Helper()
	return prepareHoldWorkflow(t, f, diagnostics, holdWorkflowFixture{document: patchChannelWorkflow})
}

type holdWorkflowFixture struct {
	grants        []admissioncontract.GrantEvidence
	runID, commit string
	document      string
	defaultHold   bool
}

func prepareHoldWorkflow(t *testing.T, f deliveryFixture, diagnostics io.Writer, input holdWorkflowFixture) (argojob.Config, *wf.Workflow) {
	t.Helper()
	db := f.o.c.store
	workflows := &patchWorkflows{}
	name, err := identityname.Name(identityname.Key{Repository: f.run.Repo}, identityname.PipelineCI)
	if err != nil {
		t.Fatal(err)
	}
	config := argojob.Config{Runs: db, Progress: db, Workflows: workflows,
		Accounts: argofake.Accounts{Names: map[string]string{name: "pipeline-uid"}},
		Now:      f.o.c.clock.Now, Logger: slog.New(slog.NewTextHandler(diagnostics, nil))}
	policy := argoworkflow.Policy{}
	helperImage := configureHoldFixtureSecrets(t, &config, input.grants, &policy)

	preparer := newTestExecutor(t, config)
	ttl := time.Minute
	if input.defaultHold {
		ttl = 180 * time.Second
	}
	hooks := preparer.Hooks(nativebinding.Preparation{Repository: f.run.Repo, File: ".oberth/build.yaml", Assist: true, HelperImage: helperImage, HoldTTL: ttl})
	document := []byte(input.document)
	sha := cmp.Or(input.commit, strings.Repeat("a", 40))
	runID := cmp.Or(input.runID, "abcdef1234567890abcdef1234567890")
	revision := sourcecontract.Revision{Repository: f.run.Repo, Commit: sha}
	hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: f.run.RepositoryID, Revision: revision,
			Export: sourcecontract.Export{Ref: sourcecontract.Ref{Name: "refs/heads/topic", ObjectSHA: sha, CommitSHA: sha}, DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: sha, CommitSHA: sha}}}, nil
	}
	request := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeSubmit, Repository: f.run.Repo,
		RunID: runID, Ref: "refs/heads/topic", ObjectSHA: sha, CommitSHA: sha, FileBlob: sha, Trigger: model.TriggerBranch,
		SelectedFile: ".oberth/build.yaml", Document: document, Grants: input.grants,
		SourceReceipt:   sourcecontract.Receipt{Version: 1, Revision: revision, ObjectSHA: sha, File: ".oberth/build.yaml", Blob: sha, DocumentDigest: sourcecontract.Digest(document)},
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: f.o.c.config.PipelineNamespace, PipelineAccount: name}}
	prepared, err := argoworkflow.Prepare(t.Context(), request, policy, hooks)
	if err != nil {
		t.Fatal(err)
	}
	plan := prepared.View().Plan
	if len(plan.Entries) == 0 {
		t.Fatal("hold fixture has no steps", plan)
	}
	requireHoldFixturePlan(t, plan)

	a := actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}
	ci := model.CIRequest{ReceiveID: request.RunID, Repo: request.Repository, Ref: request.Ref, ObjectSHA: sha, CommitSHA: &sha, Trigger: model.TriggerBranch, Actor: a, Assist: new(true), AssistDefault: input.defaultHold}
	_, err = db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID, Repository: ci.Repo, Actor: a, Runs: []stateport.Acceptance{{Request: ci, Prepared: prepared}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := preparer.Create(t.Context(), prepared)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveProgress(t.Context(), b.RunID, stateport.Progress{Steps: []stepmodel.RunStep{{Path: plan.Entries[0].Path, Name: "build", Status: stepmodel.StepRunning}}}); err != nil {
		t.Fatal(err)
	}
	return config, workflows.Object
}

func configurePatchChannels(t *testing.T, config *argojob.Config, w *wf.Workflow, now func() time.Time) {
	t.Helper()

	w.Status = wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{"node": {ID: "node", Name: w.Name, TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeRunning}}}
	controller := true
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "held-pod", Namespace: w.Namespace, UID: "held-pod-uid",
		Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
		Annotations:     map[string]string{"workflows.argoproj.io/node-id": "node", "workflows.argoproj.io/node-name": w.Name},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: &controller}}},
		Spec:   core.PodSpec{Containers: []core.Container{{Name: "main"}}},
		Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "main", Ready: true, State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
	config.Pods = &argofake.Pods{Object: pod, ExecFunc: func(_ context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "status" || q.Command[1] == "pickup" {
			_, err := fmt.Fprintf(q.Err, "oberth-hold: ")
			if err != nil {
				return err
			}
			status := map[string]any{"t": "held", "generation": 1, "original_exit": 7, "heldSince": now(), "offered_at": now(), "ttl": 1200, "remaining_ms": 60000}
			if q.Command[1] == "pickup" {
				status["operation_id"] = "logs"
			}
			return json.NewEncoder(q.Err).Encode(status)
		}
		if q.Command[1] != "preview" {
			return fmt.Errorf("unexpected patch operation: %s", q.Command[1])
		}
		capture := assistpatch.Capture{Changes: map[string]assistpatch.Change{patchChannelPath: {File: assistpatch.File{Data: []byte(patchChannelCanary + "\n")}}}}
		if err := json.NewEncoder(q.Out).Encode(capture); err != nil {
			return err
		}
		_, err := fmt.Fprint(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":0,\"generation\":1,\"operation_id\":\"patch-preview\"}\n")
		return err
	}}
	config.Cache = &argofake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		return io.NopCloser(bytes.NewReader(archive.Bytes())), map[string]int64{}, nil
	}
}

func configureHoldFixtureSecrets(t *testing.T, config *argojob.Config, grants []admissioncontract.GrantEvidence, policy *argoworkflow.Policy) string {
	t.Helper()
	helperImage := "oberth.ci/helper:1"
	if len(grants) > 0 {
		ca, _ := authority(t, config.Now())
		config.SecretStore = runtimeconfig.SecretDelivery{Address: "https://store.invalid", ServerName: "store.invalid", CAPEM: string(ca), Access: runtimeconfig.SecretStoreAccess{Mount: "test", AuthMount: "kubernetes", WriterRole: "test-writer", StepRole: "test-step", ServerNamespace: "server", PipelineNamespace: "runs", ServerAccount: "server", Audience: "test-store"}}
		accounts := config.Accounts.(argofake.Accounts)
		for _, grant := range grants {
			account, err := identityname.Name(grant.Key(), identityname.StepCI)
			if err != nil {
				t.Fatal(err)
			}
			accounts.Names[account] = "secret-step-uid"
		}
		policy.SecretPresent = func(context.Context, admissioncontract.GrantEvidence) (bool, error) { return true, nil }
		helperImage = "oberth.ci/helper@sha256:" + strings.Repeat("a", 64)
	}
	return helperImage
}

func requireHoldFixturePlan(t *testing.T, plan admissioncontract.Plan) {
	t.Helper()
	for _, entry := range plan.Entries {
		if entry.SecretRoute && entry.HoldPatchOnly == "" {
			if entry.HoldArmed {
				t.Fatal("secret fixture step armed a hold", entry)
			}
			continue
		}
		if !entry.HoldArmed || !entry.HoldEligible {
			t.Fatal("hold fixture is not assistable", plan)
		}
	}
}
