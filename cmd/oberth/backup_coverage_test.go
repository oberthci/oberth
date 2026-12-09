package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

const excludedLogCoverage = "Retained log bodies and index are excluded; restore does not recover logs."

func TestBackupAndOfflineRestoreDiscloseExcludedLogs(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	review, err := installer.ReviewRestore(t.Context(), f.config.Archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{f.archive, review} {
		encoded, err := json.Marshal(value)
		if err != nil || !strings.Contains(string(encoded), `"log_hint":"`+excludedLogCoverage) {
			t.Fatal("JSON coverage omitted excluded logs", string(encoded), err)
		}
	}
	for _, format := range []string{"text", "json"} {
		r := installationRequest{name: "restore", flags: installationFlags("restore")}
		if err := r.flags.Set("output", format); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := printRestoreReview(&output, r, review); err != nil || !strings.Contains(strings.Join(strings.Fields(output.String()), " "), excludedLogCoverage) {
			t.Fatal("offline restore hid excluded logs", format, output.String(), err)
		}
	}
	r := installationRequest{name: "backup", flags: installationFlags("backup")}
	var output bytes.Buffer
	if err := (installationSession{request: r}).backupResult(&output, f.archive, nil); err != nil || !strings.Contains(strings.Join(strings.Fields(output.String()), " "), excludedLogCoverage) {
		t.Fatal("backup output hid excluded logs", output.String(), err)
	}
}

func checkRestoreLogCoverage(t *testing.T, result installer.Result) {
	t.Helper()
	if result.LogHint != excludedLogCoverage || !strings.Contains(restoreJSON(t, result), `"log_hint":"`+excludedLogCoverage) {
		t.Fatal("restore JSON hid excluded logs", restoreJSON(t, result))
	}
	var output bytes.Buffer
	if err := showInstallation(&output, result); err != nil || !strings.Contains(strings.Join(strings.Fields(output.String()), " "), excludedLogCoverage) {
		t.Fatal("restore output hid excluded logs", output.String(), err)
	}
}
