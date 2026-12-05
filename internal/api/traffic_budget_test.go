package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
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
	if skillBytes > 31500 || descriptions > 11000 || skillBytes+descriptions > 42500 {
		t.Fatal("model prose exceeded its byte budget; remove duplication before adding guidance")
	}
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
