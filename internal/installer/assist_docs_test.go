package installer_test

import (
	"os"
	"strings"
	"testing"
)

func TestAssistExecPermissionGuidesMatchGate(t *testing.T) {
	for _, path := range []string{
		"../../charts/oberth/README.md", "../../docs/plans/c9-install-and-upgrade.md",
	} {
		t.Run(path, func(t *testing.T) {
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Join(strings.Fields(string(body)), " ")
			for _, required := range []string{
				"single assist gate", "`create` on core `pods/exec`",
				"server namespace's `oberth` ServiceAccount in the pipeline namespace",
				"disabled releases grant the server no exec permission",
				"controller always has pipeline `pods/exec` create for cancellation, deadlines and sidecar stops", "security.md#keys-recovery-and-trust",
			} {
				if !strings.Contains(text, required) {
					t.Errorf("permission guide omits gate contract: %q", required)
				}
			}
			for _, stale := range []string{"log/exec", "Pod delete is the only additional server permission"} {
				if strings.Contains(text, stale) {
					t.Errorf("permission guide retains unconditional grant: %q", stale)
				}
			}
		})
	}
}
