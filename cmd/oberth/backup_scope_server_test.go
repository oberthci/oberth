package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
)

func TestEssentialRestoredServerServesIssuesAndAdmitsRun(t *testing.T) {
	t.Parallel()
	source := newDeliveryFixture(t)
	issue, err := source.o.c.store.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "keep issue", Body: "keep comments", Repo: source.run.Repo, Upstream: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	options := stateport.Options{Protocol: stateport.DefaultProtocol(), Schema: store.Schema}
	var archive bytes.Buffer
	if _, err := source.o.c.store.Snapshot(t.Context(), options, &archive); err != nil {
		t.Fatal(err)
	}
	f := fixtureServer(t)
	f.config.Protocol = options.Protocol
	f.config.DatabaseFile = filepath.Join(t.TempDir(), "restored.db")
	backup, err := store.NewBackup(f.config.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.Restore(t.Context(), stateport.RestoreRequest{Options: options, Destination: f.config.DatabaseFile}, &archive); err != nil {
		t.Fatal(err)
	}
	// Native processes use the existing server fixture; issue reads and run
	// acceptance execute against the restored durable store while HTTP is live.
	f.deps.constructors.ServiceNew = func(ctx context.Context, c *composition) (Part, error) {
		part, err := f.service(ctx, c)
		if err != nil {
			return part, err
		}
		c.views.Issues.Handler = &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{Run: func(ctx context.Context) (apicontract.IssuePage, error) {
			issues, err := c.store.Issues(ctx, nil, model.IssueFilter{Limit: 50})
			return apicontract.IssuePage{Issues: issues, Total: len(issues)}, err
		}}
		return part, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := f.start(ctx)
	if status := readStatus(t, f.client(f.config.Listen.HTTPS), "/readyz"); status != 200 {
		t.Fatal("restored server is not ready", status)
	}
	assertRestoredIssueHTTP(t, f, issue)

	if _, err := f.c.store.Run(t.Context(), source.run.ID); err == nil {
		t.Fatal("old run history survived")
	}
	admitRestoredRun(t, f.c.store, source.run)
	cancel()
	if err := <-done; err != nil {
		t.Fatal("restored server failed", err)
	}
}

func admitRestoredRun(t *testing.T, db *store.Store, original stateport.Run) {
	t.Helper()
	view := original.Admission
	view.RunID = "after-restore"
	prepared, err := admissioncontract.Seal(view)
	if err != nil {
		t.Fatal(err)
	}
	a := actor.Actor{Identity: "operator", AuthMethod: "cert"}
	ci := model.CIRequest{ReceiveID: "after-restore", Repo: original.Repo, Ref: original.Ref, ObjectSHA: original.ObjectSHA, CommitSHA: original.CommitSHA, Actor: a, Trigger: model.TriggerBranch}
	result, err := db.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: ci.ReceiveID, Repository: ci.Repo, Actor: a, Runs: []stateport.Acceptance{{Request: ci, Prepared: prepared}}})
	if err != nil || len(result.Runs) != 1 || result.Runs[0].ID != "after-restore" {
		t.Fatal("restored server did not admit a run", result, err)
	}
}

func assertRestoredIssueHTTP(t *testing.T, f *serverFixture, issue model.Issue) {
	t.Helper()
	issue.View = "backlog"
	issue.Delivery = "none" // A batch can deliver an issue without a branch.
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.config.Public.URL+"/api/issues", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer valid")
	response, err := f.client(f.config.Listen.HTTPS).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var page apicontract.IssuePage
	if err := json.NewDecoder(response.Body).Decode(&page); err != nil || response.StatusCode != 200 || len(page.Issues) != 1 || !reflect.DeepEqual(page.Issues[0], issue) {
		t.Fatal("restored server hid issue", response.StatusCode, page, err)
	}
}
