package argojob

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
)

func artifactRuntime(t *testing.T, inputs map[string]string) holdRuntime {
	t.Helper()
	r, _ := testHoldRuntime(t)
	raw, err := json.Marshal(inputs)
	if err != nil {
		t.Fatal(err)
	}
	previous := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_INPUTS" {
			return string(raw)
		}
		return previous(key)
	}
	return r
}

func TestArtifactInputWritesPassFirstAttempt(t *testing.T) {
	for _, assisted := range []bool{false, true} {
		input := t.TempDir()
		command := []string{"sh", "-c", `printf 'cache entry' > "$1/cache"`, "sh", input}
		if !assisted {
			if out, err := exec.Command(command[0], command[1:]...).CombinedOutput(); err != nil {
				t.Fatal(string(out), err)
			}
			continue
		}
		template := &wf.Template{Container: &core.Container{Command: command}, Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "cache", Path: input}}}}
		if err := wrapHold(t.Context(), nativeLeaf{template: template}, nativebinding.Preparation{HelperImage: "helper:1"}); err != nil {
			t.Fatal(err)
		}
		r := templateHoldRuntime(t, template.Container)
		var inputs map[string]string
		if err := json.Unmarshal([]byte(r.env("OBERTH_HOLD_INPUTS")), &inputs); err != nil {
			t.Fatal(err)
		}
		if len(inputs) != 1 || inputs["cache"] != input {
			t.Fatal("wrapper did not declare the runtime input digest scope", inputs)
		}
		checkHoldInputMountsWritable(t, template, input)
		if code := r.dispatch(t.Context(), template.Container.Command[1:], HoldIO{Out: io.Discard, Err: io.Discard}); code != 0 {
			t.Fatal("assisted cache-writing command failed", code)
		}
		if got, err := os.ReadFile(filepath.Join(input, "cache")); err != nil || string(got) != "cache entry" {
			t.Fatal(string(got), err)
		}
	}
}

func templateHoldRuntime(t *testing.T, main *core.Container) holdRuntime {
	t.Helper()
	r, _ := testHoldRuntime(t)
	previous := r.env
	r.env = func(key string) string {
		for _, v := range main.Env {
			if v.Name == key && v.ValueFrom == nil {
				return v.Value
			}
		}
		return previous(key)
	}
	return r
}

func checkHoldInputMountsWritable(t *testing.T, template *wf.Template, input string) {
	t.Helper()
	var patch core.PodSpec
	if template.PodSpecPatch != "" {
		if err := json.Unmarshal([]byte(template.PodSpecPatch), &patch); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range patch.Containers {
		for _, m := range c.VolumeMounts {
			if m.MountPath == input && m.ReadOnly {
				t.Fatal("assistance made the first attempt's writable cache read-only")
			}
		}
	}
}

func TestHoldExecChangingInputRefusesResume(t *testing.T) {
	input := filepath.Join(t.TempDir(), "built")
	if err := os.WriteFile(input, []byte("producer build"), 0644); err != nil {
		t.Fatal(err)
	}
	r := artifactRuntime(t, map[string]string{"built": input})
	o, socket := startTestHoldOwner(t, r)
	_, next := sendHold(t, socket, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "edit", Op: "exec", Argv: []string{"sh", "-c", `printf 'modified build' > "$1"`, "sh", input}})
	if f := finalHold(t, next); f.Type != "exit" || f.Code != 0 {
		t.Fatal(f)
	}
	_, next = sendHold(t, socket, fixRequest(1, "resume"))
	f := next()
	if f.Type != "refused" || f.Reason != "input artifact built changed during the hold" || f.Generation != 1 || f.OperationID != "resume" {
		t.Fatal("changed input was accepted", f)
	}
	select {
	case <-o.dispatch:
		t.Fatal("refused resume dispatched the authored command")
	default:
	}
}
