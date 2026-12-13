package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/client"
)

func TestMaintenanceHoldCommandKeepsInstallationProfile(t *testing.T) {
	for _, command := range []string{"upgrade", "rollback"} {
		t.Run(command, func(t *testing.T) {
			body := maintenanceHoldTextCase(t, command, 1)
			base := maintenanceCommandProfiles(t)
			for _, line := range strings.Split(body, "\n") {
				if !strings.Contains(line, "oberth run hold release ") {
					continue
				}
				assertMaintenanceCommandProfile(t, line, base)
				return
			}
			t.Fatal("no hold release command")
		})
	}
}

func maintenanceCommandProfiles(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"installed", "other-host"} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(client.Profile{ServerURL: "https://" + name + ".example"})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "installation.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

func assertMaintenanceCommandProfile(t *testing.T, line, base string) {
	t.Helper()
	words, ok := shellWords(line)
	if !ok {
		t.Fatal(line)
	}
	profile := "other-host"
	if strings.HasPrefix(words[0], "OBERTH_PROFILE=") {
		profile = strings.TrimPrefix(words[0], "OBERTH_PROFILE=")
		words = words[1:]
	}
	if words[0] != "oberth" {
		t.Fatal(line)
	}
	options, _, problems := parseCommon(words[1:])
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	resolved, err := client.Resolve(options.transport, base, func(key string) string {
		if key == "OBERTH_PROFILE" {
			return profile
		}
		return ""
	})
	if err != nil || resolved.URL != "https://installed.example" {
		t.Fatalf("maintenance target installed, printed command resolves to %q: %v; %s", resolved.URL, err, line)
	}
}
