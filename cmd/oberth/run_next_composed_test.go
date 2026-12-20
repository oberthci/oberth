package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

func TestComposedRunNextAdviceAcrossReaders(t *testing.T) {
	for _, status := range []stepmodel.RunStatus{
		stepmodel.RunPassed, stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunFailed, stepmodel.RunCancelled,
	} {
		t.Run(string(status), func(t *testing.T) {
			f := newDeliveryFixture(t)
			run := persistAdviceRun(t, f, status)
			svc := composedAdviceService(t, f)
			for _, caller := range []actor.Actor{
				{Identity: run.Origin.Actor, AuthMethod: "cert", Scope: []string{run.Repo}},
				{Identity: "worker", AuthMethod: "cert", Scope: []string{run.Repo}},
				{Identity: "administrator", AuthMethod: "cert", Admin: true},
				{Identity: "push-only", AuthMethod: "cert", Scope: []string{run.Repo, reponame.PushOnlyScope}},
			} {
				t.Run(caller.Identity, func(t *testing.T) {
					checkComposedRunNext(t, svc.Bindings(), apicontract.Caller{Actor: caller, CredentialID: caller.Identity}, run)
				})
			}
			t.Run("outside scope", func(t *testing.T) {
				checkRunNextHidden(t, svc.Bindings(), run)
			})
		})
	}
}

// A caller who may not see the run learns neither its state nor a next command.
func checkRunNextHidden(t *testing.T, bindings apicontract.Bindings, run stateport.Run) {
	t.Helper()
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "stranger", AuthMethod: "cert", Scope: []string{"origin/team/other"}}, CredentialID: "stranger"}
	app, out, diag := fixtureCaller(t, bindings, caller)
	for _, args := range [][]string{{"run", "get", run.ID}, {"commit", "status", *run.CommitSHA, "--repo", run.Repo}, {"commit", "status", *run.CommitSHA}} {
		out.Reset()
		diag.Reset()
		code := app.run(t.Context(), args)
		text := out.String() + diag.String()
		if code == 0 || strings.Contains(text, "next: ") || strings.Contains(text, run.Ref) || strings.Contains(text, " "+string(run.Status)) {
			t.Errorf("%v answered a stranger with code %d: %s", args, code, text)
		}
	}
}

func persistAdviceRun(t *testing.T, f deliveryFixture, status stepmodel.RunStatus) stateport.Run {
	t.Helper()
	const id = "abababababababababababababababab"
	sha, main := strings.Repeat("b", 40), strings.Repeat("a", 40)
	ref := "refs/heads/topic"
	revision := sourcecontract.Revision{Repository: f.run.Repo, Commit: sha}
	hooks := admissioncontract.PrepareHooks{OfflineValidation: true, BindSource: func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
		return sourcecontract.Binding{Descriptor: d, RepositoryID: f.run.RepositoryID, Revision: revision,
			Export: sourcecontract.Export{Ref: sourcecontract.Ref{Name: ref, ObjectSHA: sha, CommitSHA: sha},
				DefaultBranch: sourcecontract.Ref{Name: "refs/heads/main", ObjectSHA: main, CommitSHA: main}}}, nil
	}}
	req := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeInspect, Repository: f.run.Repo, RunID: id,
		Ref: ref, CommitSHA: sha, ObjectSHA: sha, FileBlob: sha, Trigger: model.TriggerBranch,
		SelectedFile: ".oberth/build.yaml", Document: []byte(patchChannelWorkflow),
		IdentityRequest: admissioncontract.IdentityRequest{Namespace: f.o.c.config.PipelineNamespace}}
	req.SourceReceipt = sourcecontract.Receipt{Version: 1, Revision: revision, ObjectSHA: sha,
		File: req.SelectedFile, Blob: sha, DocumentDigest: sourcecontract.Digest(req.Document)}
	prepared, err := argoworkflow.Prepare(t.Context(), req, argoworkflow.Policy{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	author := actor.Actor{Identity: "author", AuthMethod: "cert"}
	ci := model.CIRequest{ReceiveID: id, Repo: req.Repository, Ref: ref, CommitSHA: &sha, ObjectSHA: sha, Trigger: req.Trigger, Actor: author}
	db := f.o.c.store
	accepted, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: id, Repository: ci.Repo, Actor: author,
		Runs: []stateport.Acceptance{{Request: ci, Prepared: prepared}}})
	if err != nil {
		t.Fatal(err)
	}
	run := accepted.Runs[0]
	writeAdviceStatus(t, db, run, status)
	run, err = db.Run(t.Context(), run.ID)
	if err != nil || run.Status != status || run.DefaultBranch() != "refs/heads/main" {
		t.Fatalf("persisted status=%s default=%s: %v", run.Status, run.DefaultBranch(), err)
	}
	return run
}

func writeAdviceStatus(t *testing.T, db *store.Store, run stateport.Run, status stepmodel.RunStatus) {
	t.Helper()
	update := stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: status}
	if status == stepmodel.RunRunning || status == stepmodel.RunFailed {
		step := run.Admission.Plan.Entries[0]
		stepStatus := stepmodel.StepRunning
		if status == stepmodel.RunFailed {
			stepStatus = stepmodel.StepFailed
		}
		err := db.SaveProgress(t.Context(), run.ID, stateport.Progress{Steps: []stepmodel.RunStep{
			{Path: step.Path, Name: step.Name, Status: stepStatus},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if status != stepmodel.RunQueued && status != stepmodel.RunRunning {
		if err := db.Finish(t.Context(), stateport.Action{}, update); err != nil {
			t.Fatal(err)
		}
	}
}

func composedAdviceService(t *testing.T, f deliveryFixture) *service.Service {
	t.Helper()
	db, absent := f.o.c.store, collectedNativePorts{}
	svc, err := service.New(t.Context(), service.Config{
		Publications: db, Promotions: db, MovingGit: absent, HoldStore: db, Holds: absent, Runs: db, Catalog: db, Events: db,
		Git: absent, Source: serviceSource{defaultBranch: "refs/heads/main"}, Exec: f.o, Starter: absent, Logs: serverLogs{f.o},
		Authority: retainedReadAuthority{}, Now: apifake.NewClock().Now, NewID: func() string { return "unused" },
		OnError: func(err error) { t.Error(err) }, AfterFunc: func(d time.Duration, fn func()) service.Timer { return time.AfterFunc(d, fn) },
		AdviceFile: func(context.Context, string, string) (gitport.Ref, gitport.File, error) {
			main := *f.run.CommitSHA
			return gitport.Ref{Name: "refs/heads/main", ObjectSHA: main, CommitSHA: main},
				gitport.File{Bytes: []byte("uplinks_may_promote: true\n")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	return svc
}

func checkComposedRunNext(t *testing.T, bindings apicontract.Bindings, caller apicontract.Caller, run stateport.Run) {
	t.Helper()
	app, out, diag := fixtureCaller(t, bindings, caller)
	get := []string{"run", "get", run.ID}
	status := []string{"commit", "status", *run.CommitSHA, "--repo", run.Repo}
	read := func(args []string) (stepmodel.RunSummary, json.RawMessage) {
		t.Helper()
		out.Reset()
		if code := app.run(t.Context(), append(args, "--json")); code != 0 {
			t.Fatal(args, code, diag.String())
		}
		var got stepmodel.RunSummary
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.ID != run.ID || got.Status != run.Status {
			t.Fatal(args, "returned a different run", out.String(), err)
		}
		return got, append(json.RawMessage(nil), out.Bytes()...)
	}
	byID, getWire := read(get)
	byCommit, statusWire := read(status)
	if !reflect.DeepEqual(byID.Next, byCommit.Next) {
		t.Fatalf("run get next=%s, commit status next=%s", nextStepText(byID.Next), nextStepText(byCommit.Next))
	}
	want := composedNextCommand(run, caller.Actor)
	for _, read := range []struct {
		tool string
		args []string
		wire json.RawMessage
	}{{"run_get", get, getWire}, {"commit_status", status, statusWire}} {
		out.Reset()
		mcp, ok := Display(read.tool, read.wire)
		if code := app.run(t.Context(), read.args); code != 0 || !ok || !hasAdviceLine(out.String(), want) || !hasAdviceLine(mcp, want) {
			t.Errorf("%s wanted %q\nCLI: %s\nMCP: %s\n%s", read.tool, want, out, mcp, diag)
		}
	}
	checkComposedDashboardNext(t, app.config.Transport, run.ID, want)
}

func composedNextCommand(run stateport.Run, caller actor.Actor) string {
	switch run.Status {
	case stepmodel.RunQueued, stepmodel.RunRunning:
		return "oberth run wait " + run.ID
	case stepmodel.RunPassed:
		if caller.PushOnly() {
			return "Ask an operator to promote."
		}
		return "oberth promote " + *run.CommitSHA
	case stepmodel.RunFailed:
		return "git push oberth HEAD -o oberth.run=1"
	default:
		return "oberth log " + run.ID
	}
}

func hasAdviceLine(text, want string) bool {
	return strings.Count(text, "next: ") == 1 && strings.Contains(text, "\nnext: "+want+"\n")
}

func checkComposedDashboardNext(t *testing.T, transport http.RoundTripper, id, want string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://127.0.0.1/api/runs/"+id+"?view=dashboard", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer valid")
	reply, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer reply.Body.Close()
	var got struct {
		ID          string `json:"id"`
		NextDisplay string `json:"next_display"`
	}
	if err := json.NewDecoder(reply.Body).Decode(&got); err != nil || reply.StatusCode != 200 || got.ID != id || got.NextDisplay != want {
		t.Fatalf("dashboard code=%d next=%q want %q: %v", reply.StatusCode, got.NextDisplay, want, err)
	}
}
