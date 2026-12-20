//go:build !ci_go

package service_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
)

func TestIssueUpstreamViewerBrowser(t *testing.T) {
	t.Parallel()
	chromium, err := exec.LookPath("chromium")
	if err != nil {
		t.Fatal("browser assertion requires chromium")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "node", "../../hack/webui/issue-upstreams.mjs")
	command.Env = append(os.Environ(), "OBERTH_UI_BINARY="+binary, "OBERTH_UI_ARTIFACTS="+testwait.ShortTempDir(t), "CHROMIUM_BIN="+chromium)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("issue upstream browser: %v\n%s", err, output)
	} else {
		t.Log(string(output))
	}
}
