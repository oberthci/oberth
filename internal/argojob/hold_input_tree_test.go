package argojob

import (
	"context"
	"errors"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestHoldInputTreeChangesRefuseResume(t *testing.T) {
	for _, change := range []string{"binary bytes", "add", "remove", "rename", "mode", "symlink", "empty directory", "missing root"} {
		t.Run(change, func(t *testing.T) {
			input := t.TempDir()
			file := filepath.Join(input, "cache")
			if err := os.WriteFile(file, []byte{0, 255}, 0644); err != nil {
				t.Fatal(err)
			}
			o, socket := startTestHoldOwner(t, artifactRuntime(t, map[string]string{"cache": input}))
			if err := changeHoldInput(change, input, file); err != nil {
				t.Fatal(err)
			}
			_, next := sendHold(t, socket, fixRequest(1, "resume"))
			if frame := next(); frame.Type != "refused" || frame.Refusal != "hold_input_changed" || frame.Reason != "input artifact cache changed during the hold" {
				t.Fatal(frame)
			}
			if o.rerun != nil || len(o.dispatch) != 0 {
				t.Fatal("changed tree dispatched a rerun")
			}
		})
	}
}

func changeHoldInput(change, input, file string) error {
	switch change {
	case "binary bytes":
		return os.WriteFile(file, []byte{0, 254}, 0644)
	case "add":
		return os.WriteFile(filepath.Join(input, "new"), nil, 0644)
	case "remove":
		return os.Remove(file)
	case "rename":
		return os.Rename(file, filepath.Join(input, "other"))
	case "mode":
		return os.Chmod(file, 0755)
	case "symlink":
		return os.Symlink("cache", filepath.Join(input, "alias"))
	case "empty directory":
		return os.Mkdir(filepath.Join(input, "empty"), 0755)
	default:
		return os.RemoveAll(input)
	}
}

func TestHoldInputBaselineRefreshesAfterAuthoredFailure(t *testing.T) {
	input := t.TempDir()
	file := filepath.Join(input, "cache")
	if err := os.WriteFile(file, []byte("written by first attempt"), 0644); err != nil {
		t.Fatal(err)
	}
	r := artifactRuntime(t, map[string]string{"cache": input})
	r.command = []string{"sh", "-c", `printf 'written by rerun' > "$1"; exit 7`, "sh", file}
	r.commandEnv = controllertest.Environment()
	r.streams = HoldIO{Out: io.Discard, Err: io.Discard}
	o, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, fixRequest(1, "first"))
	if frame := next(); frame.Type != "rerunning" {
		t.Fatal("first-attempt input writes blocked rerun", frame)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	if o.finishAuthored(t.Context(), <-o.completed) || o.generation != 2 {
		t.Fatal("rerun did not hold again")
	}
	_, next = sendHold(t, socket, fixRequest(2, "second"))
	if frame := next(); frame.Type != "rerunning" {
		t.Fatal("authored rerun writes were mistaken for hold edits", frame)
	}
}

func TestHoldInputCaptureFailureRefusesResume(t *testing.T) {
	for _, inventory := range []string{"missing", "malformed"} {
		t.Run(inventory, func(t *testing.T) {
			r := artifactRuntime(t, map[string]string{"missing": filepath.Join(t.TempDir(), "missing")})
			if inventory == "malformed" {
				previous := r.env
				r.env = func(key string) string {
					if key == "OBERTH_HOLD_INPUTS" {
						return "{"
					}
					return previous(key)
				}
			}
			_, socket := startTestHoldOwner(t, r)
			_, next := sendHold(t, socket, fixRequest(1, "resume"))
			if frame := next(); frame.Type != "refused" || frame.Refusal != "hold_inputs_unavailable" {
				t.Fatal("missing baseline accepted", frame)
			}
		})
	}
}

func TestHoldInputDigestCancellationAndSpecialFiles(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := holdArtifactDigest(ctx, root); !errors.Is(err, context.Canceled) {
		t.Fatal("input scan ignored cancellation", err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := holdArtifactDigest(t.Context(), root); err == nil {
		t.Fatal("special file accepted")
	}
}
