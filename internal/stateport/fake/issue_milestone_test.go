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
