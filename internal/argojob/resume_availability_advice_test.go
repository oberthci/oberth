package argojob_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type availabilityFixedHead struct {
	service.Git
	commit string
}

func (g availabilityFixedHead) ResolveRef(ctx context.Context, _, ref string) (gitport.Ref, error) {
	return gitport.Ref{Name: ref, ObjectSHA: g.commit, CommitSHA: g.commit}, ctx.Err()
}

func (g availabilityFixedHead) ResumeAncestor(ctx context.Context, _, _, _ string) (bool, error) {
	return true, ctx.Err()
}

func TestResumeAvailabilityReachesAdvice(t *testing.T) {
	for _, scenario := range []string{"ordinary", "success-only TTL", "empty TTL", "remaining output parameters"} {
		t.Run(scenario, func(t *testing.T) {
			document := resumeDAG
			switch scenario {
			case "success-only TTL":
				document = strings.Replace(document, `"entrypoint":"main"`, `"entrypoint":"main","ttlStrategy":{"secondsAfterSuccess":1}`, 1)
			case "empty TTL":
				document = strings.Replace(document, `"entrypoint":"main"`, `"entrypoint":"main","ttlStrategy":{}`, 1)
			case "remaining output parameters":
				document = strings.Replace(document, `"container":`, `"outputs":{"parameters":[{"name":"result","value":"one"}]},"container":`, 1)
			}
			db := compositionStore(t)
			request := requestForProgress()
			registerCompositionRepository(t, db, request.Repo)
			p := compositionDocument(t, admissionInput{id: "18551855185518551855185518551855", request: request, document: []byte(document)})
			_, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
			compositionOK(t, err)
			native := &fake.Workflows{}
			executor := newTestExecutor(t, argojob.Config{Runs: db, Progress: db, Workflows: native, Pods: &fake.Pods{}, Now: resumeNow})
			binding, err := executor.Create(t.Context(), p)
			compositionOK(t, err)
			w := native.Object
			finished := meta.NewTime(compositionClock())
			w.Status = wf.WorkflowStatus{Phase: wf.WorkflowFailed, StartedAt: finished, FinishedAt: finished}
			a, b := resumeNode(w, "1", "a", wf.NodeSucceeded), resumeNode(w, "2", "b", wf.NodeFailed)
			a.Children = []string{b.ID}
			root := wf.NodeStatus{ID: w.Name, Name: w.Name, TemplateName: "main", Type: wf.NodeTypeDAG, Phase: wf.NodeFailed, Children: []string{a.ID}, OutboundNodes: []string{b.ID}, FinishedAt: finished}
			w.Status.Nodes = wf.Nodes{root.ID: root, a.ID: a, b.ID: b}
			steps := []stepmodel.RunStep{
				{Path: "a", Status: stepmodel.StepPassed, StartedAt: new(compositionClock().Add(-10 * time.Minute)), FinishedAt: new(compositionClock().Add(-2 * time.Minute))},
				{Path: "b", Status: stepmodel.StepFailed, StartedAt: new(compositionClock().Add(-2 * time.Minute)), FinishedAt: &finished.Time},
				{Path: "c", Status: stepmodel.StepPending},
			}
			compositionOK(t, db.SaveProgress(t.Context(), binding.RunID, stateport.Progress{Steps: steps}))
			r, err := db.Run(t.Context(), binding.RunID)
			compositionOK(t, err)
			compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
			fixed := strings.Repeat("f", 40)
			expected := scenario != "remaining output parameters"
			svc := conditionalService(t, db, db, func(c *service.Config) {
				c.Authority = stopFinishAuthority{}
				c.Logs = availabilityNoLogs{}
				c.Now = resumeNow
				c.Git = availabilityFixedHead{commit: fixed}
			})
			advice := collectedResumeAdvice{service: svc, run: r, actor: request.Actor, fix: fixed}
			advice.check(t, false)
			compositionOK(t, argojob.ReleaseCollected(executor, t.Context(), binding, w.DeepCopy()))
			_, planErr := argojob.PlanResume(t.Context(), argojob.ResumeInput{Predecessor: binding, Sealed: p.View(), Workflow: native.Object, RunID: "28552855285528552855285528552855", Commit: fixed, Now: resumeNow()})
			if (planErr == nil) != expected {
				t.Fatalf("fixture native plan=%v", planErr)
			}
			advice.check(t, expected)
		})
	}
}

type collectedResumeAdvice struct {
	service *service.Service
	run     stateport.Run
	actor   actor.Actor
	fix     string
}

func (a collectedResumeAdvice) check(t *testing.T, resume bool) {
	t.Helper()
	svc, r := a.service, a.run
	ctx, caller := t.Context(), apicontract.Caller{Actor: a.actor, CredentialID: a.actor.Identity}
	get, err := svc.PrepareRunGet(ctx, caller, apicontract.RunGetArgs{ID: r.ID})
	detail := readAvailabilityAdvice(t, get, err)
	wait, err := svc.PrepareRunWait(ctx, caller, apicontract.RunWaitArgs{ID: r.ID, Until: "finished"})
	result := readAvailabilityAdvice(t, wait, err)
	readStatus, err := svc.PrepareStatus(ctx, caller, apicontract.StatusArgs{Repo: r.Repo, Ref: *r.CommitSHA})
	status := readAvailabilityAdvice(t, readStatus, err)
	want, pushOpt := "push_full_run", "oberth.run=1"
	if resume {
		want, pushOpt = "push_resume", "oberth.resume=1"
	}
	if result.Run == nil {
		t.Fatal("terminal wait omitted its run")
	}
	for i, next := range []*stepmodel.NextStep{detail.Next, result.Run.Next, status.Next} {
		if next == nil || next.Before != want {
			t.Fatalf("reader %d next=%+v; want %s", i, next, want)
		}
	}
	a.checkDashboard(t, caller, "git push oberth HEAD -o "+pushOpt)
	a.checkPush(t, resume)
	page, err := svc.PrepareRunList(ctx, caller, apicontract.RunListArgs{Repo: r.Repo})
	list := readAvailabilityAdvice(t, page, err)
	if len(list.Runs) != 1 || strings.Contains(list.Runs[0].Advisory, "-o oberth.resume=1") {
		t.Fatal("summary lacks the step timing needed for resume advice", list)
	}
}

func (a collectedResumeAdvice) checkPush(t *testing.T, resume bool) {
	t.Helper()
	q := service.RefUpdate{ID: "fixed", Repo: a.run.Repo, Ref: a.run.Ref, ObjectSHA: a.fix, CommitSHA: a.fix, Actor: a.actor, Resume: resume, Run: !resume}
	opt, err := a.service.Decide(t.Context(), q)
	compositionOK(t, err)
	if (opt.Resume != nil) != resume || opt.Action != "run" || opt.ResumeReason != "" {
		t.Fatalf("recommended push was refused: want resume=%t decision=%+v", resume, opt)
	}
	if !resume {
		q.Resume, q.Run = true, false
		refused, err := a.service.Decide(t.Context(), q)
		compositionOK(t, err)
		if refused.Resume != nil || refused.ResumeReason != "run cannot resume; full run" {
			t.Fatal("ineligible resume push did not fall back", refused.ResumeReason)
		}
	}
}

func (a collectedResumeAdvice) checkDashboard(t *testing.T, caller apicontract.Caller, want string) {
	t.Helper()
	bindings, id := a.service.Bindings(), a.run.ID
	registry, err := api.Builtin(bindings)
	compositionOK(t, err)
	clock := apifake.NewClock()
	server, err := api.New(api.Config{
		Registry: registry, Auth: apifake.NewAuth(caller), Runtime: clock.Runtime(), Classify: publicerr.Classify,
		FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce),
	})
	compositionOK(t, err)
	defer server.BeginDrain()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/runs/"+id+"?view=dashboard", nil)
	req.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, req)
	var got struct {
		ID   string `json:"id"`
		Next string `json:"next_display"`
	}
	if err := json.Unmarshal(reply.Body.Bytes(), &got); err != nil || reply.Code != http.StatusOK || got.ID != id || got.Next != want {
		t.Fatalf("dashboard code=%d next=%q want %q: %v", reply.Code, got.Next, want, err)
	}
}

func readAvailabilityAdvice[T any](t *testing.T, call apicontract.Call[T], err error) T {
	t.Helper()
	compositionOK(t, err)
	result, err := call(t.Context())
	compositionOK(t, err)
	return result
}

type availabilityNoLogs struct{ service.Logs }

func (availabilityNoLogs) Usage(ctx context.Context, _ stateport.Run) (logcontract.Usage, error) {
	return logcontract.Usage{}, ctx.Err()
}
