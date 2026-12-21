package argoworkflow

import (
	"fmt"
	"os"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

//nolint:gochecknoglobals // All case directories use the same immutable oracle executable.
var controllerFixture = controllertest.Package("pkg/argoworkflow")

func TestMain(m *testing.M) {
	code := m.Run()
	if err := controllerFixture.Close(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "remove controller fixture:", err)
		code = 1
	}
	if pinnedSyncFixture.directory != "" {
		if err := os.RemoveAll(pinnedSyncFixture.directory); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "remove pinned sync fixture:", err)
			code = 1
		}
	}
	os.Exit(code)
}
