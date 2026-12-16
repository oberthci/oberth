package argojob_test

import (
	"fmt"
	"os"
	"runtime"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

//nolint:gochecknoglobals // Oracle cases have private inputs and share a read-only executable.
var holdControllerFixture = controllertest.Package("internal/argojob")

func TestMain(m *testing.M) {
	before := queueGoroutines()
	code := m.Run()
	runtime.GC()
	if after := queueGoroutines(); after != before {
		_, _ = fmt.Fprintf(os.Stderr, "work-queue goroutines before tests: %d; after cleanup: %d\n", before, after)
		code = 1
	}
	if err := holdControllerFixture.Close(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "remove controller fixture:", err)
		code = 1
	}
	os.Exit(code)
}
