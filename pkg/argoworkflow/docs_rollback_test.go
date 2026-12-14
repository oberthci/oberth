package argoworkflow

import (
	"os"
	"strings"
	"testing"
)

func TestDocumentationRollbackKeepsFinalizersAndUninstallReleases(t *testing.T) {
	raw, err := os.ReadFile("../../docs/install.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(raw)), " ")
	if !strings.Contains(text, "Rollback to v0.30.51+ keeps archive finalizers") {
		t.Error("rollback collection protection is missing")
	}
	if !strings.Contains(text, "Helm pre-delete releases archive finalizers") || strings.Contains(text, "pre-delete/rollback releases") {
		t.Error("uninstall guidance still says rollback releases archive finalizers")
	}
}
