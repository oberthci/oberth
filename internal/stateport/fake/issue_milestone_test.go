package fake_test

import (
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"testing"
)

func TestIssueMilestones(t *testing.T) {
	t.Parallel()
	contracttest.IssueMilestones(t, runFixture(t).Port.(contracttest.MilestonePort))
}

func TestMilestoneCompletion(t *testing.T) {
	contracttest.MilestoneCompletion(t, runFixture(t).Port.(contracttest.MilestonePort))
}

func TestIssueMemberships(t *testing.T) {
	contracttest.IssueMemberships(t, runFixture(t).Port.(contracttest.MilestonePort))
}

func TestMilestonePanel(t *testing.T) {
	contracttest.MilestonePanel(t, runFixture(t).Port.(contracttest.MilestonePort))
}
