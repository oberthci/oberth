package argojob_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

//nolint:gochecknoglobals // Oracle cases have private inputs and share a read-only executable.
var holdControllerFixture = controllertest.New(map[string]string{
	"oberth_slotlabel_test.go":       "testdata/slotlabel_controller_test.go",
	"oberth_defaults_decode_test.go": "testdata/defaults_decode_controller_test.go",
	"oberth_common_shapes_test.go":   "testdata/common_shapes_controller_test.go",
	"oberth_artifact_mirror_test.go": "testdata/artifact_mirror_controller_test.go",
	"oberth_final_retry_test.go":     "testdata/final_retry_controller_test.go",
	"oberth_hold_test.go":            "testdata/hold_invocations_controller_test.go",
	"oberth_secret_helper_test.go":   "testdata/secret_helper_controller_test.go",
	"oberth_pod_evidence_test.go":    "testdata/pod_evidence_controller_test.go",
	"oberth_condition_test.go":       "testdata/condition_controller_test.go",
})

func TestMain(m *testing.M) {
	code := m.Run()
	if err := holdControllerFixture.Close(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "remove controller fixture:", err)
		code = 1
	}
	os.Exit(code)
}
