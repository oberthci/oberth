package argojob

import (
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestArtifactInputRetainedAcrossHeldRerun(t *testing.T) {
	checkArtifactInputRetainedAcrossHeldRerun(t, nil)
}

func TestArtifactInputRetainedAcrossHeldRerunAfterSetupDelay(t *testing.T) {
	checkArtifactInputRetainedAcrossHeldRerun(t, func(clock *holdTestClock) { clock.advance(-2 * time.Second) })
}

func checkArtifactInputRetainedAcrossHeldRerun(t *testing.T, prepareClock func(*holdTestClock)) {
	t.Helper()
	f := newPatchFixture(t)
	f.holdClock = prepareClock
	archive, manifest := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, manifest)
	input := filepath.Join(t.TempDir(), "built")
	output := filepath.Join(root, "result")
	if err := os.WriteFile(input, []byte("producer build\n"), 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, []byte{0, 255}, 0644); err != nil {
		t.Fatal(err)
	}
	owner := f.pods.owners["a"]
	previous := owner.runtime.env
	owner.runtime.env = func(key string) string {
		if key == "OBERTH_HOLD_EXCLUDES" {
			return `["result"]`
		}
		return previous(key)
	}
	owner.runtime.command = []string{"sh", "-c", `test "$(cat "$1")" = 'source fix' && test "$(cat "$2")" = 'producer build' && printf 'rerun output\n' > "$3"`, "sh", filepath.Join(root, "a"), input, output}
	owner.runtime.commandEnv = controllertest.Environment()
	owner.runtime.streams = HoldIO{Out: io.Discard, Err: io.Discard}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("source fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	checkArtifactSourcePatch(t, f, h.RunID)
	request := fixRequest(1, "artifact-fix")
	request.UID = h.PodUID
	_, next := sendHold(t, filepath.Join(owner.runtime.root, "hold.sock"), request)
	if frame := next(); frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	owner.startAuthored(t.Context(), <-owner.dispatch)
	if !owner.finishAuthored(t.Context(), <-owner.completed) || owner.authoredExit() != 0 {
		t.Fatal("artifact-consuming command did not pass")
	}
	checkArtifactRerunFiles(t, input, output)
}

func checkArtifactSourcePatch(t *testing.T, f *patchFixture, run string) {
	t.Helper()
	record, err := f.runs.Run(t.Context(), run)
	if err != nil || !reflect.DeepEqual(record.Assistance.Patch.Files, []string{"a"}) {
		t.Fatal("artifact bytes entered source patch", record.Assistance.Patch, err)
	}
}

func checkArtifactRerunFiles(t *testing.T, input, output string) {
	t.Helper()
	got, err := os.ReadFile(input)
	if err != nil || sourcecontract.Digest(got) != sourcecontract.Digest([]byte("producer build\n")) {
		t.Fatal("rerun changed retained input", err)
	}
	got, err = os.ReadFile(output)
	if err != nil || string(got) != "rerun output\n" {
		t.Fatal("rerun did not replace artifact output", string(got), err)
	}
}

func TestArtifactInputCopyIntoSourcePatch(t *testing.T) {
	f := newPatchFixture(t)
	archive, manifest := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, manifest)
	input := filepath.Join(t.TempDir(), "built")
	if err := os.WriteFile(input, []byte("producer build\n"), 0644); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "copied-input"), data, 0644); err != nil {
		t.Fatal(err)
	}
	if err = f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	record, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || !reflect.DeepEqual(record.Assistance.Patch.Files, []string{"copied-input"}) {
		t.Fatal("input copy outside declared outputs was omitted from source patch", record.Assistance.Patch, err)
	}
}
