package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

// Model-visible prose has a byte ceiling independent of the docs line limit.
// This includes both installed fallback instructions and every server reference;
// loading a second file must not silently duplicate the workflow.
func TestAgentSkillAndToolDescriptionByteBudget(t *testing.T) {
	skillBytes := 0
	for _, root := range []string{"../../agent/skills/oberth", "skills/oberth-ci"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && filepath.Ext(path) == ".md" {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				skillBytes += len(data)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	descriptions := 0
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		descriptions += len(d.Description)
	}
	t.Logf("skills=%d descriptions=%d combined=%d bytes", skillBytes, descriptions, skillBytes+descriptions)
	if skillBytes > 26589 || descriptions > 10974 || skillBytes+descriptions > 37563 {
		t.Fatal("model prose exceeded its byte budget; remove duplication before adding guidance")
	}
}

// Keep optional detail from moving back into an eagerly loaded entry point.
func TestAgentSkillFileByteBudgets(t *testing.T) {
	limits := map[string]int{
		"../../agent/skills/oberth/SKILL.md":            788,
		"../../agent/skills/oberth/references/cli.md":   5033,
		"../../agent/skills/oberth/references/setup.md": 4412,
		"skills/oberth-ci/SKILL.md":                     4235,
		"skills/oberth-ci/references/display.md":        835,
		"skills/oberth-ci/references/fix-resume.md":     3228,
		"skills/oberth-ci/references/hold-details.md":   3074,
		"skills/oberth-ci/references/observe.md":        2155,
		"skills/oberth-ci/references/patch.md":          1928,
		"skills/oberth-ci/references/retry.md":          932,
	}
	for path, limit := range limits {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > limit {
			t.Errorf("%s: %d bytes exceeds %d", path, len(data), limit)
		}
	}
}

// An agent sees only the description in tools/list: what the tool reads, how to page and what view full adds.
func TestRunGetDescriptionNamesPurposePagingAndFullView(t *testing.T) {
	for _, d := range apicontract.Definitions(apicontract.Bindings{}) {
		if d.Name != "run_get" {
			continue
		}
		for _, text := range []string{"Read run evidence and steps", "next_step_offset", "View full adds step timing, log references and attempt history."} {
			if !strings.Contains(d.Description, text) {
				t.Errorf("run_get description %q lacks %q", d.Description, text)
			}
		}
		return
	}
	t.Fatal("run_get is missing")
}

func TestToolResultsOmitDiscoveryCacheHints(t *testing.T) {
	f := setup(t, nil)
	w := rpc(f, "run_get", map[string]any{"id": "12345678"})
	assertSuccess(t, w)
	var wire struct{ Result map[string]json.RawMessage }
	if json.Unmarshal(w.Body.Bytes(), &wire) != nil {
		t.Fatal("invalid result")
	}
	for _, field := range []string{"ttlMs", "cacheScope"} {
		if wire.Result[field] != nil {
			t.Fatal("tool result carries unused discovery hint", field)
		}
	}
	if wire.Result["content"] == nil || wire.Result["structuredContent"] == nil || string(wire.Result["resultType"]) != `"complete"` {
		t.Fatal("tool result lost its payload or discriminator")
	}
}
