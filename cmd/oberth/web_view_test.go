package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
)

// Install tells the administrator how to open the web view: trust the printed
// Server CA and sign in with a bearer from the Browser access guide's command.
func TestInstallResultSaysHowToOpenTheWebView(t *testing.T) {
	var out bytes.Buffer
	if err := showInstallation(&out, installer.Result{Profile: installer.Profile{CAFile: "/profile/ca.crt"}}); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	if !strings.Contains(text, "Server CA: /profile/ca.crt") || !strings.Contains(text, strings.Join(strings.Fields(installWebView()), " ")) {
		t.Fatal("install omits the web view", out.String())
	}
	for _, text := range []string{joinedWebView("", []string{"origin"})} {
		lines := strings.Split(text, "\n")
		if len(lines) != 3 || len([]rune(lines[0])) > 120 || lines[1] != "mkdir -m 700 <private-directory>" || !strings.HasPrefix(lines[2], "oberth uplink add ") {
			t.Fatal("web view is not one short line and its command", text)
		}
		for _, guide := range []string{"--identity <unused-name> ", " --ttl 1h ", " --bearer-file <private-directory>/browser.token"} {
			if !strings.Contains(lines[2], guide) {
				t.Fatal("web view command differs from the Browser access guide", guide, lines[2])
			}
		}
	}
	if !strings.Contains(joinedWebView("", []string{"origin"}), `--scope '["origin"]'`) {
		t.Fatal("join's bearer command is not limited to the joined scope")
	}
}

// The printed command, with its placeholders filled, is one the current CLI
// accepts and sends with the intended scope and lifetime.
func TestWebViewCommandRunsAsPrinted(t *testing.T) {
	b := credentialBinding("uplink_add", "")
	handler := b.UplinkAdd.Handler.(*fake.Handler[apicontract.UplinkAddArgs, apicontract.Identity])
	app, _, diagnostic := fixture(t, b)
	lines := strings.Split(joinedWebView("", []string{"origin"}), "\n")
	if len(lines) != 3 || lines[1] != "mkdir -m 700 <private-directory>" {
		t.Fatal("printed recipe does not start with the private-directory command", lines)
	}
	directory := runWebViewMkdir(t, lines[1])
	path := filepath.Join(directory, "browser.token")
	command := strings.Fields(lines[2])
	for i, word := range command {
		command[i] = strings.NewReplacer("<unused-name>", "agent-browser", "<private-directory>/browser.token", path, "'", "").Replace(word)
	}
	if code := app.run(t.Context(), command[1:]); code != 0 {
		t.Fatal("printed web view command refused", code, diagnostic.String())
	}
	args, _, calls := handler.Observed()
	if calls != 1 || args[0].Identity != "agent-browser" || !slices.Equal(args[0].Scope, []string{"origin"}) || args[0].TTL != "1h" || len(args[0].BearerDigest) != 64 {
		t.Fatal("printed command sent another request", args, calls)
	}
}

func runWebViewMkdir(t *testing.T, line string) string {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "browser-private")
	mkdir := strings.Fields(strings.ReplaceAll(line, "<private-directory>", directory))
	if output, err := exec.Command(mkdir[0], mkdir[1:]...).CombinedOutput(); err != nil {
		t.Fatal("printed private directory command refused", err, string(output))
	}
	info, err := os.Stat(directory)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("printed recipe did not make a private directory", err)
	}
	return directory
}

// Only a new installation names the join step; an update's identities exist.
func TestAppliedUpdatePrintsNoFirstRunStep(t *testing.T) {
	for _, updated := range []bool{false, true} {
		var out bytes.Buffer
		if err := (application{}).showApplied(&out, installer.Result{Next: "next", Updated: updated}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), strings.Join(strings.Fields(installWebView()), " ")) {
			t.Fatal("apply omits shared web sign-in recipe", out.String())
		}
		if strings.Contains(out.String(), "oberth join") == updated {
			t.Fatal("join step shown for the wrong apply", updated, out.String())
		}
	}
}
