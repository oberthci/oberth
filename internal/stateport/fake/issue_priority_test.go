package fake_test

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stateport/fake"
	"testing"
)

func TestIssuePriorities(t *testing.T) {
	contracttest.IssuePriorities(t, runFixture(t).Port.(contracttest.MilestonePort))
}

func TestIssuePriorityInvalidList(t *testing.T) {
	_, err := runFixture(t).Port.(*fake.Runs).Issues(t.Context(), nil, model.IssueFilter{Priority: "urgent", Limit: 10})
	if err == nil {
		t.Fatal("invalid priority filter accepted")
	}
}

func TestIssueTabPriorities(t *testing.T) {
	contracttest.IssueTabPriorities(t, runFixture(t).Port.(contracttest.MilestonePort))
}
