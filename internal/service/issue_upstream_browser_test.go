//go:build !ci_go

package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/oberthci/oberth/internal/testwait"
	"os"
	"os/exec"
	"testing"
)

func TestIssueUpstreamViewerBrowser(t *testing.T) {
	t.Parallel()
	chromium, err := exec.LookPath("chromium")
	if err != nil {
		t.Fatal("browser assertion requires chromium")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("browser assertion requires node >= 22 with WebSocket")
	}
	if err := browserNodeCapabilities(t.Context(), node); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), node, "../../hack/webui/issue-upstreams.mjs")
	command.Env = append(os.Environ(), "OBERTH_UI_BINARY="+binary, "OBERTH_UI_ARTIFACTS="+testwait.ShortTempDir(t), "CHROMIUM_BIN="+chromium)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("issue upstream browser: %v\n%s", err, output)
	}
	t.Log(string(output))
}

func browserNodeCapabilities(ctx context.Context, node string) error {
	probe := exec.CommandContext(ctx, node, "-p", `JSON.stringify({major: Number(process.versions.node.split('.')[0]), websocket: typeof WebSocket === 'function'})`)
	var stderr bytes.Buffer
	probe.Stderr = &stderr
	output, err := probe.Output()
	var capability struct {
		Major     int  `json:"major"`
		WebSocket bool `json:"websocket"`
	}
	if err != nil {
		return fmt.Errorf("browser node probe: %w: %s", err, stderr.String())
	}
	if json.Unmarshal(output, &capability) != nil || capability.Major < 22 || !capability.WebSocket {
		return fmt.Errorf("browser assertion requires node >= 22 with WebSocket (probe: %s, stderr: %s)", output, stderr.String())
	}
	return nil
}
