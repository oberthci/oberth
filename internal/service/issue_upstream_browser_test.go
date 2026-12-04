package service_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
)

func TestIssueUpstreamViewerBrowser(t *testing.T) {
	chromium, err := exec.LookPath("chromium")
	if err != nil {
		t.Skip("browser assertion requires chromium")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("browser assertion requires node >= 22 with WebSocket")
	}
	requireBrowserNode(t, node)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), node, "../../hack/webui/issue-upstreams.mjs")
	command.Env = append(os.Environ(), "OBERTH_UI_BINARY="+binary, "OBERTH_UI_ARTIFACTS="+t.TempDir(), "CHROMIUM_BIN="+chromium)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("issue upstream browser: %v\n%s", err, output)
	}
	t.Log(string(output))
}

func requireBrowserNode(t *testing.T, node string) {
	t.Helper()
	probe := exec.CommandContext(t.Context(), node, "-p", `JSON.stringify({major: Number(process.versions.node.split('.')[0]), websocket: typeof WebSocket === 'function'})`)
	var stderr bytes.Buffer
	probe.Stderr = &stderr
	output, err := probe.Output()
	var capability struct {
		Major     int  `json:"major"`
		WebSocket bool `json:"websocket"`
	}
	if err != nil || json.Unmarshal(output, &capability) != nil || capability.Major < 22 || !capability.WebSocket {
		t.Skipf("browser assertion requires node >= 22 with WebSocket (probe: %s, stderr: %s, error: %v)", output, stderr.String(), err)
	}
}
