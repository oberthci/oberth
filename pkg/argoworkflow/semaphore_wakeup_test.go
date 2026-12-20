package argoworkflow

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

//nolint:gochecknoglobals // Both cases run the same immutable race executable.
var pinnedSyncFixture struct {
	once      sync.Once
	directory string
	err       error
}

func TestPinnedSemaphoreWaiterWakes(t *testing.T) {
	t.Parallel()
	testPinnedSync(t, "TestOberthSemaphoreWaiterWakes")
}

func TestPinnedFailedWorkflowReleasesEveryPermit(t *testing.T) {
	t.Parallel()
	testPinnedSync(t, "TestOberthFailedWorkflowReleasesEveryPermit")
}

func testPinnedSync(t *testing.T, test string) {
	t.Helper()
	ctx := controllerContext(t)
	module := controllertest.Module(ctx, t)
	pinnedSyncFixture.once.Do(func() {
		pinnedSyncFixture.directory, pinnedSyncFixture.err = os.MkdirTemp(os.Getenv("GOTMPDIR"), "pinned-sync-")
		if pinnedSyncFixture.err == nil {
			pinnedSyncFixture.err = compilePinnedSync(ctx, module, pinnedSyncFixture.directory)
		}
	})
	if pinnedSyncFixture.err != nil {
		t.Fatal(pinnedSyncFixture.err)
	}
	command := exec.CommandContext(ctx, filepath.Join(pinnedSyncFixture.directory, "sync.test"),
		"-test.paniconexit0", "-test.count=1", "-test.timeout=120s", "-test.run=^"+test+"$", "-test.v")
	command.Dir = pinnedSyncFixture.directory
	command.Env = controllertest.Environment()
	raw, err := controllerOutput(command)
	if err != nil || !strings.Contains(string(raw), "--- PASS: "+test+" (") {
		t.Fatalf("pinned semaphore reproduction: %v\n%s", err, raw)
	}
}

func compilePinnedSync(ctx context.Context, module, directory string) error {
	entries, err := os.ReadDir(filepath.Join(module, "workflow/sync"))
	if err != nil {
		return err
	}
	// Compile only the pinned sync package and this fixture in a private module.
	// No upstream tests, controller, database or cluster is started.
	sources := map[string]string{
		"go.mod":                      "../../go.mod",
		"go.sum":                      "../../go.sum",
		"oberth_wakeup_test.go":       "testdata/semaphore_wakeup_test.go",
		"oberth_failed_locks_test.go": "testdata/failed_workflow_locks_test.go",
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			sources[name] = filepath.Join(module, "workflow/sync", name)
		}
	}
	for name, source := range sources {
		raw, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(directory, name), raw, 0600); err != nil {
			return err
		}
	}
	command := exec.CommandContext(ctx, "go", "test", "-race", "-mod=readonly", "-p=1", "-buildvcs=false",
		"-c", "-o", "sync.test", ".")
	command.Dir = directory
	command.Env = controllertest.Environment()
	if raw, err := controllerOutput(command); err != nil {
		return fmt.Errorf("compile pinned semaphore tests: %w\n%s", err, raw)
	}
	return nil
}
