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
		seedViewFixture(t, s, viewClaimFixture{claim: "never"}, s.options.Clock().UTC())
		execute(t, s.writer, `UPDATE issues SET value=json_set(value,'$.title',null,'$.branch','fix/1')`)
		_, err := s.RunIssues(t.Context(), scope, stateport.IssueBranch{Ref: "fix/1"})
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
