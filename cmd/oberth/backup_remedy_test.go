package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingBackupAccessRemedyParses(t *testing.T) {
	root := filepath.Clean("../..")
	texts := remedyFileTexts(t, root, filepath.Join(root, "internal/installer/installation_backup.go"))
	found := 0
	for _, text := range texts {
		if !strings.HasPrefix(text.Text, "Run oberth secretstore setup --backup-only") {
			continue
		}
		found++
		assertBackupRemedyParses(t, text.Text)
	}
	if found != 1 {
		t.Fatal("expected exactly one backup setup remedy", found)
	}
}

func assertBackupRemedyParses(t *testing.T, text string) {
	t.Helper()
	if len(text) > 120 {
		t.Fatal("backup remedy exceeds 120 characters", text)
	}
	command, ok := strings.CutSuffix(strings.TrimPrefix(text, "Run oberth "), "; retry.")
	if !ok {
		t.Fatal("backup remedy is not one command template", text)
	}
	words := strings.Fields(command)
	row, ok := installationCommandFor(words)
	if !ok || row.name != "secretstore setup" {
		t.Fatal("backup remedy names an unknown command", command)
	}
	flags := installationFlags(row.name)
	rest, err := installationArgs(row, flags, words[len(strings.Fields(row.name)):])
	if err != nil || len(rest) != 0 {
		t.Fatal("backup remedy command does not parse", command, rest, err)
	}
	r := installationRequest{name: row.name, flags: flags}
	if !r.enabled("backup-only") || r.text("unseal-file") != "" {
		t.Fatal("backup remedy changes scope or mixes authorities", command)
	}
	for _, flag := range []string{"config", "ca-file", "token-file"} {
		if r.text(flag) == "" {
			t.Fatal("backup remedy omits an input file", flag, command)
		}
	}
}
