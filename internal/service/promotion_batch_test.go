package service_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestPromoteCarriesPreparedBatchEvidence(t *testing.T) {
	f := setup(t)
	issue, err := f.store.native.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Kind: model.IssueManual, Title: "parser repair", Repo: repository, Upstream: "origin"})
	if err != nil {
		t.Fatal(err)
	}
	f.seed(stepmodel.RunPassed)
	f.moving.Prepare = func(_ context.Context, q gitport.PromotionRequest) (gitport.Promotion, error) {
		return gitport.Promotion{RevertedCommits: []string{strings.Repeat("f", 40)}, Result: gitport.Ref{Name: q.Target.Name, ObjectSHA: q.Source.Commit, CommitSHA: q.Source.Commit}, Commits: map[string]string{q.Source.Commit: fmt.Sprintf("fix: parser repair (#%d)", issue.ID)}}, nil
	}
	out := promote(t, f)
	p, err := f.store.Promotion(t.Context(), out.ID)
	if err != nil || len(p.IssueIDs) != 1 || p.IssueIDs[0] != issue.ID || len(p.IssueCommits[issue.ID]) != 1 || len(p.RevertedCommits) != 1 {
		t.Fatal("promotion lost prepared commit evidence", p.IssueIDs, err)
	}
}
