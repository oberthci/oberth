package controllertest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Package returns the controller cases owned by one Oberth test package.
func Package(name string) *Fixture {
	fixture := New(sources()[name])
	fixture.prepared = true
	return fixture
}

// sources is shared by local fixtures and the combined CI oracle.
func sources() map[string]map[string]string {
	return map[string]map[string]string{
		"internal/argojob": {
			"oberth_slotlabel_test.go":       "testdata/slotlabel_controller_test.go",
			"oberth_defaults_decode_test.go": "testdata/defaults_decode_controller_test.go",
			"oberth_common_shapes_test.go":   "testdata/common_shapes_controller_test.go",
			"oberth_artifact_mirror_test.go": "testdata/artifact_mirror_controller_test.go",
			"oberth_final_retry_test.go":     "testdata/final_retry_controller_test.go",
			"oberth_hold_test.go":            "testdata/hold_invocations_controller_test.go",
			"oberth_secret_helper_test.go":   "testdata/secret_helper_controller_test.go",
			"oberth_pod_evidence_test.go":    "testdata/pod_evidence_controller_test.go",
			"oberth_condition_test.go":       "testdata/condition_controller_test.go",
		},
		"pkg/argoworkflow": {
			"oberth_controller_test.go":       "testdata/controller_test.go",
			"oberth_source_driver_test.go":    "testdata/source_driver_test.go",
			"oberth_source_copy_test.go":      "testdata/source_copy_test.go",
			"oberth_installer_status_test.go": "testdata/installer_status_test.go",
			"oberth_cancelled_locks_test.go":  "testdata/cancelled_locks_test.go",
			"oberth_cancellation_test.go":     "testdata/cancellation_test.go",
			"oberth_native_ordering_test.go":  "testdata/native_ordering_test.go",
			"oberth_retry_policy_test.go":     "testdata/retry_policy_test.go",
			"oberth_zero_retry_test.go":       "testdata/zero_retry_test.go",
		},
		"internal/installer": {"oberth_cap_reload_test.go": "testdata/cap_reload_controller_test.go"},
	}
}

// Prepare builds all controller cases with the same compiler as local fixtures.
// The caller owns directory and retains the returned binary as a CI artifact.
func Prepare(ctx context.Context, directory string) (string, error) {
	command := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}", "github.com/argoproj/argo-workflows/v4")
	raw, err := command.Output()
	if err != nil {
		return "", err
	}
	files := map[string]string{}
	for pkg, cases := range sources() {
		for name, source := range cases {
			if _, exists := files[name]; exists {
				return "", fmt.Errorf("duplicate controller case: %s", name)
			}
			files[name] = filepath.Join(pkg, source)
		}
	}
	fixture := New(files)
	temporary, err := os.MkdirTemp(directory, "build-")
	if err != nil {
		return "", err
	}
	fixture.directory = temporary
	defer func() { _ = fixture.Close() }()
	binary, err := fixture.build(ctx, strings.TrimSpace(string(raw)))
	if err != nil {
		return "", err
	}
	destination := filepath.Join(directory, "controller.test")
	if err := os.Rename(binary, destination); err != nil {
		return "", err
	}
	return destination, nil
}
