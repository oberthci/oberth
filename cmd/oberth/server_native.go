package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	typed "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

func (o *serverOwners) nativePart(ctx context.Context) (Part, error) {
	ns := o.c.config.PipelineNamespace
	workflows := o.cluster.Argo.ArgoprojV1alpha1().Workflows(ns)
	pods := o.cluster.Kube.CoreV1().Pods(ns)
	hub, err := argowatch.New(argowatch.Config{Namespace: ns, Now: o.c.clock.Now, Workflows: workflows, Pods: pods, Nodes: o.cluster.Kube.CoreV1().Nodes()})
	if err != nil {
		return Part{}, err
	}
	o.c.watch = hub.Run
	o.c.health.watch = hub.Healthy
	o.podAt = hub.PodAt
	metrics := &argojob.Metrics{}
	o.c.health.nativeIncomplete = metrics.IncompleteEvidence.Load
	prepareChild := func(ctx context.Context, v admissioncontract.PreparedView, id int64) (*admissioncontract.PreparedAdmission, error) {
		return o.wiring.PrepareScheduledChild(ctx, v, id)
	}
	o.native = argojob.New(argojob.Config{VolumeClaims: o.cluster.Kube.CoreV1().PersistentVolumeClaims(ns), Volumes: o.cluster.Kube.CoreV1().PersistentVolumes(), CheckReference: o.admissionObject, Events: o.cluster.Kube.CoreV1().Events(ns), NodeConditions: o.cluster.Kube.CoreV1().Nodes(), PatchStore: assistpatch.NewCheckpoints(filepath.Join(filepath.Dir(o.c.config.DatabaseFile), "assist-patches")), AssistSource: o.assistPatchSource, AssistChanges: o.cache.SourceChanges, InstanceID: o.c.config.Namespace, TaskResults: o.cluster.Argo.ArgoprojV1alpha1().WorkflowTaskResults(ns), SecretStore: o.c.stepDelivery(), Infrastructure: o.c.logs, Children: scheduleChildren{o.c}, ChildRuns: o.c.store, PrepareChild: prepareChild, Keeper: o.cache, Metrics: metrics, Workflows: argojob.WorkflowClient{Client: o.cluster.Argo.ArgoprojV1alpha1(), Namespace: ns}, Accounts: o.cluster.Kube.CoreV1().ServiceAccounts(ns), Pods: nativePods{PodInterface: pods, owner: o}, Collection: o.collectionClients(ns), Runs: o.c.store, Progress: o.c.store, Timing: o.c.store, Reporter: nativeReporter{o}, HoldListeners: nativeReporter{o}, Logs: o.c.logs, Cache: hub, Now: o.c.clock.Now, Logger: slog.New(slog.NewTextHandler(o.c.diagnostic, nil))})
	return Part{Name: "native execution", Run: o.native.Run, Close: func(context.Context) error {
		o.native.Shutdown()
		o.sources.closeRun("")
		return nil
	}}, nil
}

// assistPatchSource reads only the recorded local commit, without a forge fetch.
func (o *serverOwners) assistPatchSource(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
	tree, err := o.cache.SourceTree(ctx, b.Revision)
	if err != nil {
		return nil, nil, err
	}
	stage, err := o.cache.Stage(ctx, b)
	return stage.Body, tree, err
}

func (o *serverOwners) collectionClients(namespace string) argojob.NativeClients {
	kube, argo := o.cluster.collectionKube, o.cluster.collectionArgo
	if kube == nil {
		kube = o.cluster.Kube
	}
	if argo == nil {
		argo = o.cluster.Argo
	}
	return argojob.NativeClients{Workflows: argojob.WorkflowClient{Client: argo.ArgoprojV1alpha1(), Namespace: namespace}, Pods: nativePods{PodInterface: kube.CoreV1().Pods(namespace), owner: o}}
}

// errPodExecUnavailable reports a cluster client without an exec transport
// (for example a fake clientset); hold reads then degrade instead of panicking.
var errPodExecUnavailable = errors.New("pod exec is unavailable on this cluster client")

type nativePods struct {
	typed.PodInterface
	owner *serverOwners
}

func (p nativePods) Logs(ctx context.Context, name string, opts core.PodLogOptions) (io.ReadCloser, error) {
	return p.PodInterface.GetLogs(name, &opts).Stream(ctx)
}
func (p nativePods) Exec(ctx context.Context, r argojob.ExecRequest) error {
	c := p.owner
	rc, ok := c.cluster.Kube.CoreV1().RESTClient().(*rest.RESTClient)
	if c.cluster.REST == nil || !ok || rc == nil {
		return errPodExecUnavailable
	}
	request := rc.Post().Namespace(c.c.config.PipelineNamespace).Resource("pods").Name(r.Pod).SubResource("exec").VersionedParams(&core.PodExecOptions{Container: r.Container, Command: r.Command, Stdin: r.In != nil, Stdout: r.Out != nil, Stderr: r.Err != nil}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(c.cluster.REST, "POST", request.URL())
	if err != nil {
		return err
	}
	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: r.In, Stdout: r.Out, Stderr: r.Err})
}

type nativeReporter struct{ owner *serverOwners }

func (r nativeReporter) Finished(ctx context.Context, id string, o argojob.Observation) error {
	return r.owner.service.Finished(ctx, service.FinishedRun{RunID: id, Steps: o.Steps, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
}
func (r nativeReporter) Held(ctx context.Context, h model.HeldNotice) error {
	return r.owner.service.Held(ctx, h)
}

func (r nativeReporter) HoldResult(ctx context.Context, h model.LiveHold) error {
	return r.owner.service.ObserveHold(ctx, h)
}

func (r nativeReporter) HoldListened(ctx context.Context, id string) (bool, error) {
	if r.owner.c != nil && r.owner.c.api != nil {
		ctx = stateport.WithSessionEnds(ctx, r.owner.c.api.SessionEnds())
	}
	return r.owner.service.HoldListened(ctx, id)
}
