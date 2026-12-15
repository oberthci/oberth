package fake_test

import (
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"testing"
)

func TestIssuePriorities(t *testing.T) {
	contracttest.IssuePriorities(t, runFixture(t).Port.(contracttest.MilestonePort))
}
