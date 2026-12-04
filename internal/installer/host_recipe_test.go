package installer

import (
	"os"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestHostGuideRecipeMatchesValidatedProfile(t *testing.T) {
	raw, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(raw), "## Single-node host recipe\n")
	if !ok {
		t.Fatal("missing operator recipe")
	}
	_, block, ok := strings.Cut(section, "```yaml\n")
	if !ok {
		t.Fatal("missing exact native configuration")
	}
	block, _, ok = strings.Cut(block, "\n```")
	if !ok {
		t.Fatal("unclosed native configuration")
	}
	var got map[string]any
	if err := yaml.Unmarshal([]byte(block), &got); err != nil {
		t.Fatal(err)
	}
	want := hostFixture(t)
	want["kubeReserved"] = map[string]any{}
	if !reflectHostEqual(got, want) {
		t.Fatal("operator recipe differs from validated native profile", got, want)
	}
	if !strings.Contains(section, "/var/lib/rancher/k3s/agent/etc/kubelet.conf.d/") || !strings.Contains(section, "k3s >=1.32") {
		t.Fatal("recipe omits host path/version boundary")
	}
}
