package service_test

import (
	"encoding/json"
	"fmt"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestRVNextFormLongAuthorFailure(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.ID = strings.Repeat("a", 64)
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	nextSnapshot(&r)
	f.store.native.SeedRun(r)
	got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: r.ID})
	if err != nil {
		t.Fatal(err)
	}
	printed := nextTestText(got.Next)
	want := "oberth log " + r.ID
	if printed != want {
		t.Fatalf("next has %d characters: %q; base prints %q", len([]rune(printed)), printed, want)
	}
}

func TestRVNextFormIssueBudgetRemedy(t *testing.T) {
	p := people(t)
	sample := createTask(t, p, "origin", "")
	projected := sample.Clone()
	projected.ID++
	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	large := createTask(t, p, "origin", strings.Repeat("b", model.IssueBytes-len(raw)))
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(milestoneHTTPCaller(false)))
	body := scopeMCPBody(t, scopedMCPRequest(server, "issue_get_many", fmt.Sprintf(`{"ids":[%d,%d]}`, large.ID, sample.ID)))
	var got struct {
		Issues []struct {
			ID    int64
			Error *struct {
				Reason string
				Remedy stepmodel.NextStep
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Issues) != 2 || got.Issues[0].Error == nil {
		t.Fatal(body, err)
	}
	remedy := got.Issues[0].Error.Remedy
	wire, _ := json.Marshal(remedy)
	t.Logf("budget refusal for issue %d recommends %s", large.ID, wire)
	if remedy.Name != "issue_get" || remedy.Arguments["id"] != float64(large.ID) {
		t.Fatalf("issue budget remedy lost the rejected issue selector: %s", wire)
	}
	args, err := json.Marshal(remedy.Arguments)
	if err != nil {
		t.Fatal(err)
	}
	recovered := scopeMCPBody(t, scopedMCPRequest(server, remedy.Name, string(args)))
	var issue model.Issue
	if err := json.Unmarshal([]byte(recovered), &issue); err != nil || issue.ID != large.ID || issue.Body != large.Body {
		t.Fatal("following the remedy did not recover the complete issue", len(recovered), err)
	}
}
