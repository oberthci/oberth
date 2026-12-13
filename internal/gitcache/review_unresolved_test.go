package gitcache_test

import (
 "testing"
 "github.com/oberthci/oberth/internal/gitcache/gittest"
 "github.com/oberthci/oberth/internal/gitport"
 "github.com/oberthci/oberth/internal/model"
 "github.com/oberthci/oberth/internal/sourcecontract"
)

func TestReviewDiscardedMergeIsNotIssueEvidence(t *testing.T) {
 f := gittest.New(t)
 c := f.Cache(t,nil)
 f.Git(t,f.Work,"checkout","-b","repair")
 f.Write(t,"repair.txt",[]byte("repair\n"))
 fix := f.CommitFileAt(t,"fix: repair parser (#42)",testedDate)
 f.Git(t,f.Work,"checkout","-b","landing",f.Commit)
 f.Git(t,f.Work,"merge","--no-ff","-s","ours","repair","-m","omit this repair from the batch")
 source := f.Git(t,f.Work,"rev-parse","HEAD")
 f.Git(t,f.Store(),"fetch",f.Work,source)
 p,err := c.PreparePromotion(t.Context(),gitport.PromotionRequest{Repository:gittest.Repository, Source:sourcecontract.Revision{Repository:gittest.Repository,Commit:source}, Target:gitport.Ref{Name:"refs/heads/main",ObjectSHA:f.Commit,CommitSHA:f.Commit},ActionReceipt:"review-discard"})
 if err != nil { t.Fatal(err) }
 if tree := f.Git(t,f.Store(),"rev-parse",p.Result.CommitSHA+"^{tree}"); tree != f.Git(t,f.Store(),"rev-parse",f.Commit+"^{tree}") { t.Fatal("fixture retained repair") }
 ids, branches := model.PromotionCommitIssues(p.Commits)
 _, claimed := p.Commits[fix]
 if ids[42] || branches && claimed { t.Fatalf("discarded repair attributed: subject=%t claimed-head=%t",ids[42],branches && claimed) }
}

