package argojob_test

import (
	"context"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/logcontract"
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
			compositionOK(t, argojob.ReleaseCollected(executor, t.Context(), binding, w.DeepCopy()))
			fixed := strings.Repeat("f", 40)
			_, planErr := argojob.PlanResume(t.Context(), argojob.ResumeInput{Predecessor: binding, Sealed: p.View(), Workflow: native.Object, RunID: "28552855285528552855285528552855", Commit: fixed, Now: resumeNow()})
			expected := scenario != "remaining output parameters"
			if (planErr == nil) != expected {
				t.Fatalf("fixture native plan=%v", planErr)
			}
			svc := conditionalService(t, db, db, func(c *service.Config) {
				c.Authority = stopFinishAuthority{}
				c.Logs = availabilityNoLogs{}
				c.Now = resumeNow
				c.Git = availabilityFixedHead{commit: fixed}
			})
			caller := apicontract.Caller{Actor: request.Actor}
			get, err := svc.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: r.ID})
			compositionOK(t, err)
			detail, err := get(t.Context())
			compositionOK(t, err)
			list, err := svc.PrepareRunList(t.Context(), caller, apicontract.RunListArgs{Repo: []string{r.Repo}})
			compositionOK(t, err)
			page, err := list(t.Context())
			compositionOK(t, err)
			if len(page.Runs) != 1 {
				t.Fatal("fixture list", page)
			}
			decision, err := svc.Decide(t.Context(), service.RefUpdate{ID: "fixed", Repo: r.Repo, Ref: r.Ref, ObjectSHA: fixed, CommitSHA: fixed, Actor: request.Actor, Resume: true})
			compositionOK(t, err)
			t.Logf("native planner=%v; get=%q; list=%q; receive_resume=%t fallback=%q", planErr, detail.Advisory, page.Runs[0].Advisory, decision.Resume != nil, decision.ResumeReason)
			if strings.Contains(detail.Advisory, "-o oberth.resume=1") != expected {
				t.Errorf("detail advice contradicts native eligibility: %q, want resume=%t", detail.Advisory, expected)
			}
			if strings.Contains(page.Runs[0].Advisory, "-o oberth.resume=1") {
				t.Error("summary lacks the step timing needed for resume advice", page.Runs[0].Advisory)
			}
			if (decision.Resume != nil) != expected {
				t.Errorf("receive selection contradicts native eligibility: resume=%t want=%t", decision.Resume != nil, expected)
			}
		})
	}
}

type availabilityNoLogs struct{ service.Logs }

func (availabilityNoLogs) Usage(ctx context.Context, _ stateport.Run) (logcontract.Usage, error) {
	return logcontract.Usage{}, ctx.Err()
}
