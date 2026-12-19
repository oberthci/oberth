package verifytest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/releaseverify"
)

func checkSharedFixture(t *testing.T) {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	overlay := consumerOverlay(t, root, "environment", false)
	key, _ := releaseverify.PublicKey()
	digest := sha256.Sum256(key)
	t.Chdir(filepath.Join(root, "internal/releaseverify/verifytest/testdata/overlay"))
	t.Setenv("GOFLAGS", "'-overlay="+overlay+"'")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	binary, flags, err := Build(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	command := fixtureCommand(ctx, binary, []string{"-test.timeout=2m", "-test.run=^TestForwardedOverlay$", "-test.v"})
	command.Stdout, command.Stderr = nil, nil
	command.Env = append(os.Environ(), "GOFLAGS="+flags, "OBERTH_OVERLAY_EXPECT=environment", "OBERTH_OVERLAY_PRODUCT_PIN_SHA256="+hex.EncodeToString(digest[:]))
	if raw, err := command.CombinedOutput(); err != nil {
		t.Fatalf("shared fixture lost overlay or product pin: %v\n%s", err, raw)
	}
}

func TestFixtureOverlayPreservesSourcePinAndMutation(t *testing.T) {
	t.Run("shared build", checkSharedFixture)
	directory, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), "oberth-fixture-overlay-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	canonical, err := filepath.Abs("../release-cosign.pub")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(canonical)
	if err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(directory, "existing.json")
	raw, _ := json.Marshal(map[string]any{"Replace": map[string]string{"/fixture/source.go": "/fixture/mutated.go"}})
	if err = os.WriteFile(existing, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOFLAGS", "-overlay="+existing)
	key, err := fixturePublicKey()
	if err != nil {
		t.Fatal(err)
	}
	// An extra replacement reaches only the test executable and never the pin.
	extra := map[string]string{"/fixture/probe.go": "/fixture/instrumented.go", canonical: "/fixture/other.pub"}
	files, err := fixtureOverlay(t.Context(), directory, nil, extra)
	if err != nil {
		t.Fatal(err)
	}
	overlay, err := overlayFiles(directory, files.overlay)
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := os.ReadFile(overlay[canonical])
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(canonical)
	if err != nil {
		t.Fatal(err)
	}
	caller, err := overlayFiles(directory, filepath.Join(directory, "caller.json"))
	if err != nil {
		t.Fatal(err)
	}
	type result struct{ source, embedded, mutation, extra, callerExtra string }
	want := result{string(before), string(key), "/fixture/mutated.go", "/fixture/instrumented.go", ""}
	got := result{string(after), string(embedded), overlay["/fixture/source.go"], overlay["/fixture/probe.go"], caller["/fixture/probe.go"]}
	if got != want {
		t.Fatal("fixture overlay changed source pin, lost a replacement or leaked it to products")
	}
}
