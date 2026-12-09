package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPatchInlineDoesNotReserveCredentials(t *testing.T) {
	base := t.TempDir()
	paths, err := ReserveCredentials(base, definition(t, "run_patch"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer CleanupCredentials(paths)
	if len(paths) != 0 {
		t.Fatal("patch reserved a credential destination")
	}
	input := json.RawMessage(`{"patch":"diff --git a/f b/f\n+fixed\n","available":true}`)
	output, err := SaveCredentials(input, paths)
	if err != nil || string(output) != string(input) {
		t.Fatal("patch was not returned inline", err)
	}
	if _, err := os.Stat(filepath.Join(base, "credentials")); !os.IsNotExist(err) {
		t.Fatal("patch created credentials directory", err)
	}
}

func TestBridgeReturnsPatchInline(t *testing.T) {
	b := fake.Bindings()
	const patch = "diff --git a/f b/f\n+fixed\n"
	b.RunPatch.Handler = &fake.Handler[apicontract.RunPatchArgs, apicontract.RunPatch]{Value: apicontract.RunPatch{Patch: patch, Available: true, Complete: true}}
	cfg := bridgeProfile(t, handlerTransport(server(t, b)))
	p := newBridgePeer(t, cfg)
	p.discover()
	p.tool("patch", "run_patch", map[string]any{"id": "12345678"}, nil)
	payload, refused, _, err := apicontract.ToolPayloadForID(p.frame(), json.RawMessage(`"patch"`))
	if err != nil || refused {
		t.Fatal("patch refused", err)
	}
	var got apicontract.RunPatch
	if err := json.Unmarshal(payload, &got); err != nil || got.Patch != patch || !got.Complete {
		t.Fatal("bridge lost inline patch", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Base, "credentials")); !os.IsNotExist(err) {
		t.Fatal("bridge wrote patch under profile", err)
	}
}
