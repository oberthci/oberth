//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"errors"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	clockfake "k8s.io/utils/clock/testing"
)

type patchKeepFixture struct {
	deliveryFixture
	git                *gittest.Fixture
	config             argojob.Config
	dir, storePath, id string
	timer              *clockfake.FakeClock
	forbidForge        atomic.Bool
}

func (f *patchKeepFixture) openCache(t *testing.T) *gitcache.Cache {
	t.Helper()
	c, err := gitcache.New(t.Context(), gitcache.Config{Root: filepath.Join(f.git.Root, "cache"), Scratch: filepath.Join(f.git.Root, "scratch"), Binary: f.git.Binary, LiveOwners: f.o.liveOwners, Now: f.timer.Now, Upstream: func(context.Context, string) (gitcache.Remote, error) {
		if f.forbidForge.Load() {
			t.Error("patch read contacted forge")
			return gitcache.Remote{}, context.Canceled
		}
		return gitcache.Remote{RepositoryID: 1, URL: f.git.Bare, DefaultBranch: "refs/heads/main"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func newPatchKeepFixture(t *testing.T, status stepmodel.RunStatus, mode string) *patchKeepFixture {
	t.Helper()
	f := &patchKeepFixture{deliveryFixture: newDeliveryFixture(t), git: gittest.New(t)}
	f.timer = clockfake.NewFakeClock(f.o.c.clock.Now())
	f.o.c.clock.Now = f.timer.Now
	f.o.cache = f.openCache(t)
	if err := f.o.cache.Init(t.Context(), f.run.Repo); err != nil {
		t.Fatal(err)
	}
	f.storePath = filepath.Join(f.git.Root, "cache", "origin", "team", "repo.git")
	input := holdWorkflowFixture{document: patchChannelWorkflow, commit: f.git.Commit}
	if mode == "production" {
		input.document = productionPatchDocument()
		input.grants = productionPatchGrants(f.run.Repo)
	}
	config, w := prepareHoldWorkflow(t, f.deliveryFixture, io.Discard, input)
	configurePatchChannels(t, &config, w, f.timer.Now)
	if mode == "production" {
		configureProductionPatch(t, f.deliveryFixture, &config, w)
	}
	config.AssistSource = f.o.assistPatchSource
	f.dir = filepath.Join(filepath.Dir(f.o.c.config.DatabaseFile), "assist-patches")
	config.PatchStore = assistpatch.NewCheckpoints(f.dir)
	switch mode {
	case "production":
		f.id = sealCheckedServicePatch(t, f.deliveryFixture, checkedPatchInput{config: config, workflow: w})
	case "checked":
		config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
			return [][]byte{[]byte("invented run credential")}, nil
		}
		f.id = sealCheckedServicePatch(t, f.deliveryFixture, checkedPatchInput{config: config, workflow: w})
		config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
			t.Error("retained read contacted expired secret resolver")
			return nil, context.Canceled
		}
	default:
		f.id = sealEndedServicePatch(t, f.deliveryFixture, config, w)
	}
	setOpenPatchKeepMode(t, f, mode)
	svc := endedPatchService(t, f.deliveryFixture, newTestExecutor(t, config))
	if err := svc.Finished(t.Context(), service.FinishedRun{RunID: f.id, Status: status}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	config.Pods = nil
	config.Cache = &argofake.Cache{}
	config.Workflows.(*patchWorkflows).Object = nil
	f.config = config
	f.forbidForge.Store(true)
	f.git.Git(t, f.git.Bare, "update-ref", "-d", "refs/heads/main")
	for _, ref := range []string{"refs/heads/main", "refs/oberth/upstream/heads/main"} {
		f.git.Git(t, f.storePath, "update-ref", "-d", ref)
	}
	if refs := f.git.Git(t, f.storePath, "for-each-ref", "--format=%(refname)"); refs != "" {
		t.Fatal("fixture still retains source", refs)
	}
	return f
}

func (f *patchKeepFixture) service(t *testing.T, restart bool) *service.Service {
	t.Helper()
	if !restart {
		return endedPatchService(t, f.deliveryFixture, newTestExecutor(t, f.config))
	}
	if err := f.o.cache.Close(); err != nil {
		t.Fatal(err)
	}
	f.o.cache = f.openCache(t)
	return restartEndedPatchService(t, f.deliveryFixture, f.config, f.dir)
}

func patchKeepCaller() apicontract.Caller {
	return apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
}

func (f *patchKeepFixture) offer(t *testing.T, svc *service.Service, want string) {
	t.Helper()
	read, err := svc.PrepareRunGet(t.Context(), patchKeepCaller(), apicontract.RunGetArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	record, err := read(t.Context())
	if err != nil || !strings.HasPrefix(nextStepText(record.Next), want) {
		t.Fatalf("patch offer %q, want %q (%v)", record.Next, want, err)
	}
}

// The saved patch predates upgrade: only durable run facts may restore custody.
func TestPatchKeepDeletedBranchCollectionAndRestart(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, restart := range []bool{false, true} {
			name := string(status) + map[bool]string{false: "/live", true: "/restart"}[restart]
			t.Run(name, func(t *testing.T) { checkPatchKeepLifetime(t, status, restart) })
		}
	}
}

func checkPatchKeepLifetime(t *testing.T, status stepmodel.RunStatus, restart bool) {
	t.Helper()
	f := newPatchKeepFixture(t, status, "")
	svc := f.service(t, restart)
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal(err)
	}
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	patch, err := read(t.Context())
	if err != nil || !patch.Available || !strings.Contains(patch.Patch, "+"+patchChannelCanary) {
		t.Fatal("saved patch lost after ref deletion and GC", patch, err)
	}
	f.offer(t, svc, "oberth run patch "+f.id)
	f.timer.Step(24*time.Hour - time.Nanosecond)
	f.offer(t, svc, "oberth run patch "+f.id)
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.timer.Step(time.Nanosecond)
	f.offer(t, svc, "oberth log "+f.id)
	expired, err := read(t.Context())
	if err == nil || publicerr.Classify(err).Reason() != stateport.AssistPatchExpired || expired.Patch != "" {
		t.Fatal("expired patch remained readable", expired, err)
	}
	f.assertSourceReleased(t)
}

func TestPatchKeepUpgradeAlreadyGoneSource(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	// The old collector removed the commit before upgrade. Upgrade cannot recover it.
	f.git.Git(t, f.storePath, "gc", "--prune=now")
	svc := f.service(t, true)
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal("gone saved-patch source blocked collection", err)
	}
	f.offer(t, svc, "oberth run patch "+f.id)
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	got, err := read(t.Context())
	if err == nil || publicerr.Classify(err).Reason() != stateport.AssistPatchSourceGone || got.Patch != "" {
		t.Fatal("gone source not explained", got, err)
	}
}

func (f *patchKeepFixture) assertSourceReleased(t *testing.T) {
	t.Helper()
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal(err)
	}
	if refs := f.git.Git(t, f.storePath, "for-each-ref", "--format=%(refname)", "refs/oberth/keep/"); refs != "" {
		t.Fatal("expired patch retained source", refs)
	}
	if _, err := f.o.cache.SourceTree(t.Context(), sourcecontract.Revision{Repository: f.run.Repo, Commit: f.git.Commit}); err == nil {
		t.Fatal("expired source still readable")
	}
}

func TestPatchKeepExplicitReadValidatesRecordedAdvice(t *testing.T) {
	for _, mode := range []string{"checkpoint", "secret", "secret check", "source check"} {
		t.Run(mode, func(t *testing.T) { checkUnavailableSavedPatch(t, mode) })
	}
}

func checkUnavailableSavedPatch(t *testing.T, mode string) {
	t.Helper()
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	switch mode {
	case "checkpoint":
		if err := f.config.PatchStore.Drop(f.id); err != nil {
			t.Fatal(err)
		}
	case "source check":
		f.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
			return nil, nil, context.DeadlineExceeded
		}
	default:
		f.config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
			if mode == "secret" {
				return [][]byte{[]byte(patchChannelCanary)}, nil
			}
			return nil, context.DeadlineExceeded
		}
	}
	svc := f.service(t, true)
	if err := f.o.cache.GC(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.offer(t, svc, "oberth run patch "+f.id)
	read, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id})
	if err != nil {
		t.Fatal(err)
	}
	got, err := read(t.Context())
	if err == nil || got.Available || got.Patch != "" || len(got.Files) != 0 {
		t.Fatal("unreadable patch offered or disclosed", got, err)
	}
}

type patchReadErrorNative struct {
	holdNative
	err error
}

func (n patchReadErrorNative) RunPatch(context.Context, nativebinding.RunBinding, assistpatch.ReadRequest) (assistpatch.PageResult, error) {
	return assistpatch.PageResult{}, n.err
}

func TestPatchKeepOnlyMissingCommitGetsGoneMessage(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	r, err := f.o.c.store.Run(t.Context(), f.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status stepmodel.RunStatus
		cause  error
		want   string
	}{
		{"ended missing", stepmodel.RunPassed, &gitport.AbsentError{Ref: f.git.Commit}, stateport.AssistPatchSourceGone},
		{"live missing", stepmodel.RunRunning, &gitport.AbsentError{Ref: f.git.Commit}, assistpatch.UnavailableReason},
		{"ended transient", stepmodel.RunPassed, context.DeadlineExceeded, assistpatch.UnavailableReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r.Status = tc.status
			original := assistpatch.Unavailable(tc.cause)
			_, err := (heldRuns{patchReadErrorNative{err: original}}).Patch(t.Context(), r, apicontract.RunPatchArgs{ID: r.ID})
			if publicerr.Classify(err).Reason() != tc.want || !errors.Is(err, tc.cause) {
				t.Fatal("patch adapter changed failure scope or private cause", err, tc.want)
			}
		})
	}
}

func TestPatchKeepBlocksArchiveAndRemoveUntilExpiry(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "")
	body, err := f.o.cache.Archive(t.Context(), f.run.Repo)
	if body != nil {
		_ = body.Close()
	}
	assertSavedPatchRetainedError(t, f.id, err)
	assertSavedPatchRetainedError(t, f.id, f.o.cache.Remove(t.Context(), f.run.Repo))
	f.timer.Step(24 * time.Hour)
	body, err = f.o.cache.Archive(t.Context(), f.run.Repo)
	if err != nil {
		t.Fatal("expired patch blocked archive", err)
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.o.cache.Remove(t.Context(), f.run.Repo); err != nil {
		t.Fatal("expired patch blocked repository removal", err)
	}
}

func assertSavedPatchRetainedError(t *testing.T, id string, err error) {
	t.Helper()
	var retained *gitcache.RetainedError
	if !errors.As(err, &retained) || retained.Owner != id {
		t.Fatal("saved patch did not protect repository", err, id)
	}
}

type checkedPatchInput struct {
	config       argojob.Config
	workflow     *wf.Workflow
	exportReason string
}

func sealCheckedServicePatch(t *testing.T, f deliveryFixture, input checkedPatchInput) string {
	config, w, exportReason := input.config, input.workflow, input.exportReason
	t.Helper()
	dispatches := checkpointTransport(t, &config)
	native := newTestExecutor(t, config)
	id := w.Annotations[nativebinding.RunIDAnnotation]
	r, err := f.o.c.store.Run(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	binding := recordedRunBinding(r)
	holds, err := native.Holds(t.Context(), binding)
	if err != nil || len(holds) != 1 {
		t.Fatal("hold missing", holds, err)
	}
	h := holds[0]
	var exportNote string
	err = native.HoldResume(t.Context(), argojob.HoldResumeRequest{Binding: binding, Hold: h, ExportNote: func(note string) { exportNote = note }, BeforeResume: func(ctx context.Context) (string, error) {
		current, err := f.o.c.store.Run(ctx, id)
		if err != nil {
			return "", err
		}
		err = f.o.c.store.Assist(ctx, stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: id, Revision: current.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: binding.Workflow.UID, Generation: h.Generation}})
		return "resume-op", err
	}, BeforeDispatch: func(context.Context) error { return nil }})
	if exportReason != "" && (err != nil || *dispatches != 1 || exportNote != fmt.Sprintf("Step %q: %s.", r.Admission.Plan.StepSelector(h.Step), exportReason)) {
		t.Fatal("export note refused or misdescribed repair", err, *dispatches, exportNote)
	}

	if err != nil || *dispatches != 1 {
		t.Fatal("checked resume failed", *dispatches, err)
	}
	return id
}

func TestPatchFactsCheckedSealSurvivesEndPodsRestartAndDeletedBranch(t *testing.T) {
	f := newPatchKeepFixture(t, stepmodel.RunPassed, "checked")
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
		t.Fatal("missing captured step", r.Assistance, err)
	}
	for _, step := range []string{"", r.Assistance.Steps[0]} {
		call, err := svc.PrepareRunPatch(t.Context(), patchKeepCaller(), apicontract.RunPatchArgs{ID: f.id, Step: step})
		if err != nil {
			t.Fatal(err)
		}
		got, err := call(t.Context())
		if err != nil || !got.Available || got.Patch != string(expected.Patch) || got.SHA256 != expected.Metadata.Digest {
			t.Fatal("retained checked patch changed", step, got, err)
		}
	}
	f.offer(t, svc, "oberth run patch "+f.id)
}

func TestPatchFactsComposedExportCheckNeverRefusesResume(t *testing.T) {
	for _, mode := range []string{"secret", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			f := newDeliveryFixture(t)
			config, w := preparePatchChannel(t, f, io.Discard)
			configurePatchChannels(t, &config, w, f.o.c.clock.Now)
			config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
			config.PatchSecrets = func(context.Context, stateport.Run) ([][]byte, error) {
				if mode == "secret" {
					return [][]byte{[]byte(patchChannelCanary)}, nil
				}
				return nil, context.Canceled
			}
			reason := assistpatch.SecretReason
			if mode == "unavailable" {
				reason = "patch secret check unavailable"
			}
			sealCheckedServicePatch(t, f, checkedPatchInput{config: config, workflow: w, exportReason: reason})
		})
	}
}
