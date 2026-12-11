package argojob

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestPatchOnlyBindsSourceBeforeAuthoredCommand(t *testing.T) {
	r, source, outside := swappedSourceRuntime(t)
	sink := &holdReadyWriter{ready: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.run(ctx, []string{"sh", "-c", `mv "$1" "$1-delivered" && mv "$2" "$1"; exit 7`, "sh", source, outside}, HoldIO{Out: io.Discard, Err: sink})
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-sink.ready:
	case <-ctx.Done():
		t.Fatal("command did not hold")
	}
	c := assistpatch.Capture{Changes: map[string]assistpatch.Change{"a": {Before: assistpatch.File{Data: []byte("C a\n")}.Stamp(), File: assistpatch.File{Data: []byte("fixed\n")}}}}
	_, next := sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "swap", Op: "apply", Submission: &c})
	if f := finalHold(t, next); f.Type != "refused" {
		t.Fatal("changed delivered root accepted", f)
	}
	got, err := os.ReadFile(filepath.Join(source, "a"))
	if err != nil || string(got) != "C a\n" {
		t.Fatal("outside source changed", err)
	}
	_, next = sendHold(t, filepath.Join(r.root, "hold.sock"), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "plain", Op: "rerun"})
	if f := finalHold(t, next); f.Type != "refused" || f.Refusal != "hold_source_changed" {
		t.Fatal("rerun accepted replaced root", f)
	}
}

func swappedSourceRuntime(t *testing.T) (holdRuntime, string, string) {
	t.Helper()
	r, _ := testHoldRuntime(t)
	source := filepath.Join(t.TempDir(), "source")
	outside := t.TempDir()
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{source, outside} {
		if err := os.WriteFile(filepath.Join(dir, "a"), []byte("C a\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r.sourceRoot = source
	previous := r.env
	r.env = func(k string) string {
		if k == "OBERTH_HOLD_SOURCE" || k == "OBERTH_HOLD_PATCH_ONLY" {
			return "1"
		}
		return previous(k)
	}

	return r, source, outside
}
