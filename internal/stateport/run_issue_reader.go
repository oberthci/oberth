package stateport

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
)

// RunIssueReader projects scoped branch issues and stored commit mentions for a run.
type RunIssueReader interface {
	RunIssuesForRun(context.Context, IssueScope, IssueBranch, string) ([]model.Issue, bool, error)
}
