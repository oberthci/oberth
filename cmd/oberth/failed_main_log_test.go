package main

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const failedMainOutput = "clang-format: invalid formatting\nnative detail restricted is ordinary step output\n"

func TestFailedMainLogsAfterSuccessfulInitAcrossViews(t *testing.T) {
	t.Parallel()
	checkFailedMainLogsAcrossViews(t, false)
}

func TestReviewTerminalNodeBeforeMainExitAcrossViews(t *testing.T) {
	checkFailedMainLogsAcrossViews(t, true)
}

func checkFailedMainLogsAcrossViews(t *testing.T, terminalFirst bool) {
	t.Helper()
	reader, run := realServerLogReaderFor(t, starterWorkflow(), "19131913191319131913191319131913")
	projectFailedMainOrder(t, reader, run, terminalFirst)
	captureFailedMain(t, reader, run)
	svc := failedMainLogService(t, reader)
	app, out, diagnostic := fixture(t, svc.Bindings())
	for _, args := range [][]string{
		{"log", run.ID, "build"}, {"log", run.ID, "build", "--tail"}, {"log", run.ID},
		{"tool", "run_logs", "{\"id\":\"" + run.ID + "\",\"step\":\"build\"}", "--json"},
	} {
		out.Reset()
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(args, code, diagnostic.String())
		}
		if !strings.Contains(out.String(), "clang-format: invalid formatting") || strings.Contains(out.String(), "container: init") {
			t.Fatal("main output lost", args, out.String())
		}
	}
	for _, query := range []string{"?step=build", "?step=build&tail=true", ""} {
		request := httptest.NewRequest("GET", "https://127.0.0.1/api/runs/"+run.ID+"/logs"+query, nil)
		request.Header.Set("Authorization", "Bearer valid")
		response, err := app.config.Transport.RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || response.StatusCode != 200 || !strings.Contains(string(body), "clang-format: invalid formatting") {
			t.Fatal("web log output lost", response.StatusCode, string(body), err)
		}
	}
	checkFailedMainLogAuthority(t, svc, run)
}

func checkFailedMainLogAuthority(t *testing.T, svc *service.Service, run stateport.Run) {
	t.Helper()
	upstream, _, _ := strings.Cut(run.Repo, "/")
	for _, admin := range []bool{false, true} {
		caller := apicontract.Caller{Actor: actor.Actor{Identity: "reader", AuthMethod: "cert", Admin: admin, Scope: []string{upstream}}}
		read, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: run.ID, Step: "build"})
		if err != nil {
			t.Fatal(err)
		}
		logs, err := read(t.Context())
		if err != nil || logs.Content != failedMainOutput || len(logs.Containers) != 0 {
			t.Fatal("own step output restricted", logs, err)
		}
		checkFailedMainRunGet(t, svc, caller, run.ID)
		caller.Actor.Scope = []string{"foreign"}
		if _, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: run.ID}); err == nil {
			t.Fatal("foreign reader reached retained logs")
		}
	}
}

func checkFailedMainRunGet(t *testing.T, svc *service.Service, caller apicontract.Caller, id string) {
	t.Helper()
	get, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	record, err := get(t.Context())
	if err != nil || len(record.Steps) != 1 || !strings.HasPrefix(record.Steps[0].Detail, "native detail restricted\nFailure evidence:\n") {
		t.Fatal("captured exit evidence lost", record, err)
	}
	detail := record.Steps[0].Detail
	if caller.Actor.Admin {
		if !strings.Contains(detail, "Container main: exit 123 opaque-native-SENTINEL") {
			t.Fatal("admin lost raw exit evidence", detail)
		}
	} else if strings.Contains(detail, "opaque-native-SENTINEL") || !strings.Contains(detail, "detail withheld: admin only") || !strings.Contains(detail, "Pod exit 123") {
		t.Fatal("scoped exit evidence missing or unsafe", detail)
	}

	if record.Steps[0].DisplayReason != "exited with code 123" || !record.Steps[0].HasAuthoredExit() {
		t.Fatal("run get lost observed command exit", record.Steps[0])
	}
}

func failedMainLogService(t *testing.T, reader serverLogs) *service.Service {
	t.Helper()
	return logFixtureService(t, reader, collectedNativePorts{})
}

func logFixtureService(t *testing.T, reader serverLogs, source service.Source) *service.Service {
	t.Helper()
	db, absent := reader.owner.c.store, collectedNativePorts{}
	svc, err := service.New(t.Context(), service.Config{
		Publications: db, Promotions: db, MovingGit: absent, HoldStore: db, Holds: absent,
		Runs: db, Catalog: db, Events: db, Git: absent, Source: source, Exec: reader.owner, Starter: absent,
		Logs: reader, Authority: retainedReadAuthority{}, Now: fake.NewClock().Now, NewID: func() string { return "unused" },
		OnError: func(err error) { t.Error(err) }, AfterFunc: func(d time.Duration, f func()) service.Timer { return time.AfterFunc(d, f) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func projectFailedMain(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	projectFailedMainOrder(t, reader, run, false)
}

func projectFailedMainOrder(t *testing.T, reader serverLogs, run stateport.Run, terminalFirst bool) {
	t.Helper()
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "native", Namespace: "runs", UID: "workflow-uid"}}
	w.Spec.Templates = []wf.Template{{Name: "build", Container: &core.Container{}}}
	n := wf.NodeStatus{ID: "node", Name: "native", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodePending}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: w.Namespace, UID: "pod-uid",
		Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
		Annotations:     map[string]string{"workflows.argoproj.io/node-id": n.ID, "workflows.argoproj.io/node-name": n.Name},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}}
	in := argojob.Projection{Plan: run.Admission.Plan, Workflow: w, Pods: []*core.Pod{p}}
	phases := []wf.NodePhase{wf.NodePending, wf.NodeRunning, wf.NodeFailed}
	if terminalFirst {
		phases[1] = wf.NodeFailed
	}
	for i, phase := range phases {
		n.Phase = phase
		setFailedMainPod(p, phase)
		if terminalFirst && i == 1 {
			setFailedMainPod(p, wf.NodePending)
			p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}}}
		}
		w.Status.Nodes = wf.Nodes{n.ID: n}
		observation, err := argojob.Project(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		in.Previous, in.PreviousNodes = observation.Steps, observation.Nodes
		saveReaderStep(t, reader, run, observation.Steps[0])
	}
	binding := nativebinding.RunBinding{Workflow: nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)},
		RepositoryID: run.RepositoryID, RunID: run.ID, Revision: sourcecontract.Revision{Repository: run.Repo, Commit: *run.CommitSHA},
		Ref: run.Ref, Trigger: string(run.Origin.Trigger), Identity: run.Admission.Digest, SpecSHA256: run.Admission.SpecDigest}
	db := reader.owner.c.store
	if err := db.BindWorkflow(t.Context(), stateport.Action{Actor: run.Origin.Actor}, binding); err != nil {
		t.Fatal(err)
	}
	current, err := db.Run(t.Context(), run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: run.ID, Revision: current.Revision, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
}

func setFailedMainPod(p *core.Pod, phase wf.NodePhase) {
	if phase == wf.NodePending {
		p.Status.Phase = core.PodPending
		p.Status.InitContainerStatuses = []core.ContainerStatus{{Name: "init", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
		return
	}
	p.Status.InitContainerStatuses = []core.ContainerStatus{
		{Name: "init", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}},
		{Name: "init-artifact-oberth", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{}}},
	}
	p.Status.Phase = core.PodRunning
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	if phase == wf.NodeFailed {
		p.Status.Phase = core.PodFailed
		p.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 123, Message: "opaque-native-SENTINEL"}}
	}
}

func captureFailedMain(t *testing.T, reader serverLogs, run stateport.Run) {
	t.Helper()
	for _, name := range []string{"init", "init-artifact-oberth", "main"} {
		entry := runlog.ContainerLog{NodeID: "node", Step: run.Admission.Plan.Entries[0].Path, PodUID: "pod-uid", PodName: "pod", Namespace: "runs", Container: name, Main: name == "main"}
		reservation, err := reader.owner.c.logs.Reserve(t.Context(), run.ID, entry)
		if err != nil {
			t.Fatal(err)
		}
		body := ""
		if entry.Main {
			body = failedMainOutput
		}
		if err := reservation.Capture(t.Context(), runlog.CaptureRequest{Source: io.NopCloser(strings.NewReader(body))}); err != nil {
			t.Fatal(err)
		}
	}
}
