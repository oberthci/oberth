package installer

import (
	"os"
	"strings"
	"testing"
)

func TestHostGuideLinksCanonicalNativeRecipe(t *testing.T) {
	raw, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "k3s >=1.32") || !strings.Contains(string(raw), "../hack/capacity/README.md#s1a-host-profile") {
		t.Fatal("operator guide omits host version or canonical recipe")
	}
	recipe, err := os.ReadFile("../../hack/capacity/README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"## S1a: host profile", "../../internal/installer/kubelet-profile.yaml", "/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/", "remove conflicting kubelet CLI flags", "save exact prior", "restart k3s once", "node configz and status"} {
		if !strings.Contains(string(recipe), required) {
			t.Fatal("native recipe omits", required)
		}
	}
	if differences := ReviewHost(hostFixture(t)); len(differences) != 1 || !strings.Contains(differences[0], "matches") {
		t.Fatal("linked native configuration is not the validated profile", differences)
	}
}
