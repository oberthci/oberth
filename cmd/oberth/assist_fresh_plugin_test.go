package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	artifact "github.com/argoproj/argo-workflows/v4/pkg/apiclient/artifact"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/sourcedelivery"
	"github.com/oberthci/oberth/internal/sourceplugin"
	"github.com/oberthci/oberth/internal/stateport"
	auth "k8s.io/api/authentication/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/clock"
)

func TestFreshAssistPluginDeliveryUnderPatchPressure(t *testing.T) {
	t.Parallel()
	for _, earlier := range []bool{false, true} {
		t.Run(fmt.Sprintf("earlier-assist-%t", earlier), func(t *testing.T) { testFreshAssistPressure(t, earlier) })
	}
}

func testFreshAssistPressure(t *testing.T, earlier bool) {
	f := prepareFreshAssistPressure(t, earlier)
	entered, release := blockFreshAssistBase(f)
	clients := freshAssistPlugin(t, f)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	background := 2
	if earlier {
		background = 1
	}
	done := make(chan error, background)
	for i := range background {
		id := fmt.Sprintf("fresh-%d", i)
		seedFreshAssistRun(t, f, id, strings.Repeat(string(rune('b'+i)), 40))
		path := filepath.Join(t.TempDir(), "source.tgz")
		client := clients(id)
		go func() { done <- client.Load(ctx, freshAssistArtifact(id), path) }()
		select {
		case <-entered:
		case err := <-done:
			t.Fatal("background delivery exited before base read", err)
		case <-ctx.Done():
			t.Fatal("background delivery did not reach base read", ctx.Err())
		}
	}
	seedFreshAssistRun(t, f, "fresh-target", strings.Repeat("f", 40))
	path := filepath.Join(t.TempDir(), "source.tgz")
	err := clients("fresh-target").Load(ctx, freshAssistArtifact("fresh-target"), path)
	close(release)
	for range background {
		if err := <-done; err != nil {
			t.Error("background load failed", err)
		}
	}
	body, readErr := os.ReadFile(path)
	if err != nil || readErr != nil || !bytes.Equal(body, f.base) {
		t.Fatal("fresh assisted plugin load lost sealed source under patch pressure", err, readErr)
	}
}

type freshAssistFixture struct {
	deliveryFixture
	base   []byte
	source func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error)
}

func prepareFreshAssistPressure(t *testing.T, earlier bool) *freshAssistFixture {
	t.Helper()
	d := newDeliveryFixture(t)
	config, workflow := preparePatchChannel(t, d, io.Discard)
	configurePatchChannels(t, &config, workflow, d.o.c.clock.Now)
	r, err := d.o.c.store.Run(t.Context(), "abcdef1234567890abcdef1234567890")
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := config.AssistSource(t.Context(), r.Admission.SourceBindings[0])
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	base, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	f := &freshAssistFixture{deliveryFixture: d, base: base, source: config.AssistSource}
	config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		return f.source(ctx, b)
	}
	dispatches := checkpointTransport(t, &config)
	f.o.native = newTestExecutor(t, config)
	if earlier {
		sealEarlierAssist(t, f, dispatches)
	}
	return f
}

func sealEarlierAssist(t *testing.T, f *freshAssistFixture, dispatches *int) {
	t.Helper()
	r, err := f.o.c.store.Run(t.Context(), "abcdef1234567890abcdef1234567890")
	if err != nil {
		t.Fatal(err)
	}
	binding := recordedRunBinding(r)
	holds, err := f.o.native.Holds(t.Context(), binding)
	if err != nil || len(holds) != 1 {
		t.Fatal("earlier hold missing", holds, err)
	}
	h := holds[0]
	err = f.o.native.HoldResume(t.Context(), argojob.HoldResumeRequest{Binding: binding, Hold: h, BeforeResume: func(ctx context.Context) (string, error) {
		current, err := f.o.c.store.Run(ctx, r.ID)
		if err != nil {
			return "", err
		}
		err = f.o.c.store.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: current.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: binding.Workflow.UID, Generation: h.Generation}})
		return "resume-op", err
	}, BeforeDispatch: func(context.Context) error { return nil }})
	if err != nil || *dispatches != 1 {
		t.Fatal("earlier assisted resume failed", *dispatches, err)
	}
	previous, err := f.o.c.store.Run(t.Context(), r.ID)
	if err != nil || previous.Assistance.Count != 1 || previous.Assistance.Patch.State != "sealed" {
		t.Fatal("earlier run did not retain one assisted patch", previous.Assistance, err)
	}
}

func blockFreshAssistBase(f *freshAssistFixture) (chan struct{}, chan struct{}) {
	entered, release := make(chan struct{}, 2), make(chan struct{})
	f.source = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		if b.Revision.Commit != strings.Repeat("f", 40) {
			entered <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}
		return io.NopCloser(bytes.NewReader(f.base)), map[string]int64{}, nil
	}
	return entered, release
}

func seedFreshAssistRun(t *testing.T, f *freshAssistFixture, id, commit string) {
	t.Helper()
	prepareHoldWorkflow(t, f.deliveryFixture, io.Discard, holdWorkflowFixture{document: patchChannelWorkflow, runID: id, commit: commit})
	r, err := f.o.c.store.Run(t.Context(), id)
	if err != nil || r.Assistance.Count != 0 || r.Assistance.Patch.Version != 0 || r.Ref != "refs/heads/topic" {
		t.Fatal("target is not a fresh run on the earlier branch", r.Assistance, err)
	}
}

func freshAssistArtifact(id string) *artifact.Artifact {
	return &artifact.Artifact{Plugin: &artifact.PluginArtifact{Name: "oberth", Key: id, Configuration: `{"version":1,"kind":"main"}`}}
}

func freshAssistPlugin(t *testing.T, f *freshAssistFixture) func(string) *sourceplugin.Client {
	t.Helper()
	k := sourcedelivery.KubernetesAuth{Review: func(_ context.Context, request *auth.TokenReview) (*auth.TokenReview, error) {
		return &auth.TokenReview{Status: auth.TokenReviewStatus{Authenticated: true, User: auth.UserInfo{Username: "system:serviceaccount:" + f.o.c.config.PipelineNamespace + ":pipeline", Extra: map[string]auth.ExtraValue{"authentication.kubernetes.io/pod-name": {request.Spec.Token}, "authentication.kubernetes.io/pod-uid": {request.Spec.Token + "-pod"}}}}}, nil
	}, Pod: func(ctx context.Context, _ string, name string) (*core.Pod, error) {
		r, err := f.o.c.store.Run(ctx, name)
		if err != nil {
			return nil, err
		}
		return &core.Pod{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: f.o.c.config.PipelineNamespace, UID: types.UID(name + "-pod"), OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: r.Origin.WorkflowName, UID: types.UID(r.Origin.NativeUID()), Controller: new(true)}}}, Spec: core.PodSpec{ServiceAccountName: "pipeline"}}, nil
	}}
	server := httptest.NewTLSServer(sourcedelivery.New(sourcedelivery.Config{Budgets: &sourcedelivery.Budgets{Exports: 1, Archives: 4, Transfers: 4, Auth: 8, WorkflowWaiters: 16}, Authenticate: k.Authenticate, Now: (clock.RealClock{}).Now,
		Run: f.o.sourceRun, Stage: func(context.Context, sourcecontract.Binding) (sourcedelivery.Staged, error) {
			return sourcedelivery.Staged{Body: io.NopCloser(bytes.NewReader(f.base)), Bytes: int64(len(f.base))}, nil
		}, Overlay: func(ctx context.Context, r sourcedelivery.Run, b sourcecontract.Binding, s sourcedelivery.Staged) (sourcedelivery.Staged, error) {
			if r.PodUID != r.ID+"-pod" {
				return s, fmt.Errorf("authenticated Pod identity lost")
			}
			overlaid, err := f.o.assistSource(ctx, r, b, s)
			if err != nil {
				t.Logf("AssistStage run=%s: %v", r.ID, err)
			}
			s = overlaid
			return s, err
		}}))
	t.Cleanup(server.Close)
	return func(id string) *sourceplugin.Client {
		token := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(token, []byte(id), 0600); err != nil {
			t.Fatal(err)
		}
		client, err := sourceplugin.New(sourceplugin.Config{Endpoint: server.URL, ServerName: "example.com", TokenFile: token, CAPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), Now: (clock.RealClock{}).Now})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		return client
	}
}
