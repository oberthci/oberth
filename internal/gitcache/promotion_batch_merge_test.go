package gitcache_test

import (
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"testing"
)

func TestPromotionGeneratedMergeDeclinesBatchEvidence(t *testing.T) {
	f := gittest.New(t)
	c := f.Cache(t, nil)
	request := divergedPromotion(t, f, targetDate, testedDate)
	p, err := c.PreparePromotion(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if p.Result.CommitSHA == request.Source.Commit || p.Commits != nil {
		t.Fatal("generated merge supplied batch attribution", p.Commits)
	}
}

func TestPromotionLinearRangeStillSuppliesBatchEvidence(t *testing.T) {
	f := gittest.New(t)
	c := f.Cache(t, nil)
	f.Git(t, f.Work, "checkout", "-b", "repair")
	f.Write(t, "repair.txt", []byte("repair\n"))
	source := f.CommitFileAt(t, "fix: repair parser (#42)", testedDate)
	f.Git(t, f.Store(), "fetch", f.Work, source)
	p, err := c.PreparePromotion(t.Context(), gitport.PromotionRequest{Repository: gittest.Repository, Source: sourcecontract.Revision{Repository: gittest.Repository, Commit: source}, Target: gitport.Ref{Name: "refs/heads/main", ObjectSHA: f.Commit, CommitSHA: f.Commit}, ActionReceipt: "linear-batch"})
	if err != nil {
		t.Fatal(err)
	}
	ids, branches := model.PromotionCommitIssues(p.Commits)
	if p.Result.CommitSHA != source || !ids[42] || !branches {
		t.Fatal("linear promotion lost batch evidence", p.Result, ids, branches)
	}
}
