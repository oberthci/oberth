package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRollbackActiveRunCollectsAfterRestoredServerFinishes(t *testing.T) {
	// The bubble paces collection in virtual time; its window still follows the
	// real test deadline, read before the bubble starts.
	window := testwait.CollectionWindow(t)
	synctest.Test(t, func(t *testing.T) { rollbackActiveRunCollection(t, window) })
}

func rollbackActiveRunCollection(t *testing.T, window time.Duration) {
	reader, run, prepared, _ := serverLogFixture(t, starterWorkflow(), "18551855185518551855185518551855")
	db, logs := reader.owner.c.store, reader.owner.c.logs
	logs.BindArchiveOwner(db)
	native := &nativefake.Workflows{}
	config := argojob.Config{Workflows: native, Runs: db, Progress: db, Logs: logs, Now: reader.owner.c.clock.Now, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	creator := newTestExecutor(t, config)
	defer func() { ctx, cancel := context.WithCancel(t.Context()); cancel(); _ = creator.Run(ctx) }()
	if _, err := creator.Create(t.Context(), prepared); err != nil {
		t.Fatal(err)
	}
	native.Object.Labels["workflows.argoproj.io/controller-instanceid"] = "oberth"
	native.Object.Finalizers = append(native.Object.Finalizers, "example.ci/guard")
	native.Object.Status.Phase = wf.WorkflowRunning
	before, _ := json.Marshal(native.Object)
	rollback := collectionRollbackFixture(t)
	rollback.session.app.config = client.Config{Now: rollback.session.engine.Now, Transport: testTransport(func(*http.Request) (*http.Response, error) { return nil, io.EOF })}
	// The real installer finalizer client would reach this transport. Returning a
	// mutation error also proves rollback no longer needs Workflow write access.
	rollback.session.engine.Cluster.Config.WrapTransport = func(http.RoundTripper) http.RoundTripper {
		return testTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/workflows") && r.URL.Query().Get("labelSelector") == "" {
				raw, err := json.Marshal(wf.WorkflowList{TypeMeta: meta.TypeMeta{APIVersion: "argoproj.io/v1alpha1", Kind: "WorkflowList"}, Items: []wf.Workflow{*native.Object.DeepCopy()}})
				if err != nil {
					return nil, err
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
			}
			t.Error("rollback attempted to release collection finalizers")
			return nil, errors.New("Workflow mutation forbidden")
		})
	}
	app, out, diagnostic := rollback.rollbackApplication(t)
	if code := app.run(t.Context(), []string{"rollback", "--release-dir", rollback.previous, "--yes"}); code != 0 {
		t.Fatal("rollback failed", code, out, diagnostic)
	}
	after, _ := json.Marshal(native.Object)
	if string(before) != string(after) || rollback.charts.History.Latest.Version != "v0.30.51" {
		t.Fatal("rollback changed an active Workflow or missed its target")
	}
	reader.finishRollbackCollection(t, run.ID, config, window)
}

func (reader serverLogs) finishRollbackCollection(t *testing.T, id string, config argojob.Config, window time.Duration) {
	t.Helper()
	native := config.Workflows.(*nativefake.Workflows)
	db := reader.owner.c.store
	// Completion happens only after rollback, with a fresh executor and durable
	// store/log ports. The collector implementation is unchanged since v0.30.51.
	w := native.Object
	artifact := wf.Artifact{Name: "build-output", ArtifactLocation: wf.ArtifactLocation{S3: &wf.S3Artifact{Key: "runs/example/output.tgz"}}}
	node := wf.NodeStatus{Outputs: &wf.Outputs{Artifacts: []wf.Artifact{artifact}}, ID: "node", Name: w.Name, TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodeSucceeded, StartedAt: meta.NewTime(config.Now()), FinishedAt: meta.NewTime(config.Now())}
	w.Status = wf.WorkflowStatus{Phase: wf.WorkflowSucceeded, Nodes: wf.Nodes{node.ID: node}}
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: w.Namespace, UID: "pod-uid", ResourceVersion: "1", Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, Annotations: map[string]string{"workflows.argoproj.io/node-id": node.ID, "workflows.argoproj.io/node-name": node.Name}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "main"}}}, Status: core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}}}}}
	pods := &nativefake.Pods{Object: pod}
	ctx, cancel := testwait.CollectionFor(t, window)
	defer cancel()
	config.Pods, config.Cache = pods, &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	config.Reporter = factsOnlyReporter{finish: func(ctx context.Context, id string, o argojob.Observation) error {
		current, err := db.Run(ctx, id)
		if err != nil {
			return err
		}
		return db.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: id, Revision: current.Revision, Status: o.Status, NativePhase: &o.Phase})
	}}
	config.Workflows = rollbackCollectedWorkflow{Workflows: native, collected: func() { cancel() }}
	if err := newTestExecutor(t, config).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := native.Object.Status.Nodes[node.ID].Outputs.Artifacts; len(got) != 1 || got[0].S3.Key != artifact.S3.Key {
		t.Fatal("collection changed artifact location", got)
	}
	reader.assertRollbackCollection(t, id, native, pods)
}

func (reader serverLogs) assertRollbackCollection(t *testing.T, id string, native *nativefake.Workflows, pods *nativefake.Pods) {
	t.Helper()
	saved, err := reader.owner.c.store.Run(t.Context(), id)
	if err != nil || saved.Status != stepmodel.RunPassed || !saved.EvidenceComplete || pods.Deletes != 1 || !slices.Equal(native.Object.Finalizers, []string{"example.ci/guard"}) {
		t.Fatal("restored server did not durably finish and collect", saved, pods.Deletes, err)
	}
	body, _, err := reader.owner.c.logs.Read(t.Context(), id, runlog.ReadRequest{OwnOnly: true})
	if err != nil || string(body) != "container output\n" {
		t.Fatal("collected run lost logs", string(body), err)
	}
	steps, err := reader.owner.c.store.Steps(t.Context(), id)
	if err != nil || len(steps) != 1 || steps[0].Status != stepmodel.StepPassed {
		t.Fatal("collected run lost step status", steps, err)
	}
}

type rollbackCollectedWorkflow struct {
	*nativefake.Workflows
	collected func()
}

func (n rollbackCollectedWorkflow) Patch(ctx context.Context, p argojob.PatchRequest) (*wf.Workflow, error) {
	w, err := n.Workflows.Patch(ctx, p)
	if err == nil && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
		n.collected()
	}
	return w, err
}

func collectionRollbackFixture(t *testing.T) signedMaintenance {
	t.Helper()
	base := t.TempDir()
	engine, charts := offlineInstallEngine(t, base)
	earlier, previous := signedInstallRelease(t, "v0.30.51")
	choices := installer.Choices{Context: "chosen", PipelineNamespace: "ci"}
	plan, err := engine.Prepare(t.Context(), earlier, choices)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	installed, err := engine.Apply(t.Context(), plan, plan.Digest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := signedInstallRelease(t, "v0.30.53")
	options := stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}
	m := installer.Maintenance{Engine: engine, Options: options}
	upgrade, err := m.PlanUpgrade(t.Context(), target, choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer upgrade.Plan.Close()
	if _, err := m.Upgrade(t.Context(), upgrade, upgrade.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	return signedMaintenance{session: installationSession{engine: engine, app: application{base: base}, choices: choices, profile: installed.Profile, name: "installed", options: options}, charts: charts, previous: previous}
}
