package argojob_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestFindBoundMissingWorkflowIsAbsence(t *testing.T) {
	t.Parallel()
	config, native, binding := observationFixture(t)
	run, err := config.Runs.Run(t.Context(), binding.RunID)
	compositionOK(t, err)
	if run.Origin.NativeUID() != binding.Workflow.UID {
		t.Fatal("fixture did not persist the verified UID", run.Origin)
	}
	native.Object = nil
	_, found, err := newTestExecutor(t, argojob.Config{Runs: config.Runs, Workflows: native}).Find(t.Context(), run)
	if err != nil || found || native.Posts != 1 || native.Gets != 1 {
		t.Fatal("bound absence became an unresolved create", found, err, native.Posts, native.Gets)
	}
}
