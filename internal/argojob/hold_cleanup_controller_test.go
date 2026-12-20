package argojob_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

func TestHoldCleanupRunsOnPinnedControllerWithUnstartedWaiter(t *testing.T) {
	t.Run("phase and receipt together", func(t *testing.T) { checkHoldCleanupOnController(t, false) })
	t.Run("receipt arrives later", func(t *testing.T) { checkHoldCleanupOnController(t, true) })
}

func checkHoldCleanupOnController(t *testing.T, late bool) {
	t.Helper()
	input := filepath.Join(t.TempDir(), "workflow.json")
	if err := os.WriteFile(input, argojob.HoldCleanupControllerInputForTest(t, late), 0600); err != nil {
		t.Fatal(err)
	}
	command := holdControllerFixture.Command(t.Context(), t, "-test.count=1", "-test.timeout=120s", "-test.run=^TestOberthHoldCleanupWithWaiter$")
	command.Env = controllertest.Environment("OBERTH_HOLD_CLEANUP_INPUT=" + input)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("pinned controller: %v\n%s", err, out)
	}
}
