package app_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestPushClaimLabelSurvivesGateAndRecovery(t *testing.T) {
	for _, recover := range []bool{false, true} {
		t.Run(fmt.Sprint(recover), func(t *testing.T) {
			checkPushClaimRecovery(t, recover)
		})
	}
}

func checkPushClaimRecovery(t *testing.T, recover bool) {
	f := newFixture(t)
	db := realStore(t)
	f.d.Runs = db
	f.d.Service = storeService{Store: db, Policy: f.runs}
	f.runs.DecideFunc = func(_ context.Context, u service.RefUpdate) (service.Decision, error) {
		d := decision(u, "")
		d.Action = "parked"
		return d, nil
	}
	v, err := db.CreateIssue(t.Context(), stateport.Action{Actor: "developer"}, model.Issue{Kind: model.IssueManual, Title: "claim from real receive preparation", Repo: request().Repository, Upstream: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	submitter := f.new(t)
	r := receive()
	r.Source = f.source
	r.ClaimAgent = "lane"
	r.ClaimHost = "local"
	r.Updates[0].Request.Ref.Name = fmt.Sprintf("refs/heads/fix/%d-work", v.ID)
	if !recover {
		if _, err := submitter.Gate(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	result, err := submitter.Deliver(t.Context(), r)
	if err != nil || len(result.Outcomes) != 1 || result.Outcomes[0].State != "parked" {
		t.Fatal(result, err)
	}
	got, err := db.Issue(t.Context(), v.ID)
	checkAppPushClaim(t, got, err)
	if _, err := submitter.Deliver(t.Context(), app.Receive{ID: r.ID}); err != nil {
		t.Fatal("receipt replay failed", err)
	}
}

func checkAppPushClaim(t *testing.T, got model.Issue, err error) {
	t.Helper()
	if err != nil || got.Lock == nil || got.Lock.Agent != "lane" || got.Lock.Owner != "developer" || got.Lock.Host != "local" {
		t.Fatal("claim option lost at app boundary", got, err)
	}
}
