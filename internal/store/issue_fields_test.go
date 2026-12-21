package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestRequiredIssueFieldsNameTheirRecord(t *testing.T) {
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	t.Run("run issues", func(t *testing.T) {
		s := testStore(t)
		var run stateport.Run
		run.Repo = atomicRepository(t, s).Canonical
		run.Ref = "refs/heads/fix/1"
		mutateRunListLink(t, s, run, 1)
		execute(t, s.writer, `UPDATE issues SET value=json_remove(value,'$.title') WHERE id=100001`)
		_, _, err := s.RunIssuesForRun(t.Context(), scope, stateport.IssueBranch{Repo: run.Repo, Ref: run.Ref}, run.ID)
		requireRecordFormat(t, err, issueRecord)
	})
	for _, path := range []string{"$.title", "$.state"} {
		t.Run("milestone "+path, func(t *testing.T) {
			s := testStore(t)
			seedViewFixture(t, s, viewClaimFixture{claim: "never"}, s.options.Clock().UTC())
			execute(t, s.writer, `UPDATE issues SET revision=revision+1,value=json_set(value,'$.kind','milestone','`+path+`',null)`)
			_, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{State: "open", Limit: 20, Workspace: true})
			requireRecordFormat(t, err, issueRecord)
		})
	}
}
