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

func TestIssueBrowserNodeCapabilities(t *testing.T) {
	// Exercise the extra child descriptors used for Chrome DevTools traffic.
	command := exec.CommandContext(t.Context(), "node", "-e", `
		const {spawn} = require('node:child_process');
		const child = spawn(process.execPath, ['-e',
			"const fs = require('node:fs'); fs.writeFileSync(4, fs.readFileSync(3));"],
			{stdio: ['ignore', 'ignore', 'inherit', 'pipe', 'pipe']});
		let reply = '';
		child.stdio[4].setEncoding('utf8').on('data', chunk => reply += chunk);
		child.stdio[3].end('{"id":1}\0');
		child.on('close', code => {
			if (code !== 0 || reply !== '{"id":1}\0') process.exitCode = 1;
		});
	`)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("browser Node pipes: %v\n%s", err, output)
	}
}
