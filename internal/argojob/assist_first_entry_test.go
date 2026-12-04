package argojob

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistManifestForgeryBeforeFirstHold(t *testing.T) {
	f := newPatchFixture(t)
	h, root, reran := forgedManifestHold(t, f)
	r := f.pods.runtimes[h.PodName]
	var err error
	var output, diag bytes.Buffer
	args := append(holdOperation(h, "exec", "edit")[1:], "--", "sh", "-c", `printf 'unreviewed edit\n' > "$1"`, "sh", filepath.Join(root, "a"))
	if code := r.client(t.Context(), args, HoldIO{Out: &output, Err: &diag}); code != 0 {
		t.Fatal(code, diag.String())
	}
	var capture assistpatch.Capture
	if err = f.e.patchRPC(t.Context(), h, "capture", &capture); err == nil {
		t.Fatal("forged capture policy hid the tracked edit", capture)
	}

	dispatched := false
	q := HoldResumeRequest{Binding: f.binding, Hold: h, BeforeResume: func(context.Context) (string, error) { return "resume", nil }, BeforeDispatch: func(context.Context) error { dispatched = true; return nil }}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{"a": {TemplateName: "leaf"}}}}
	if err = f.e.resumeHeld(t.Context(), q, w); err == nil || publicerr.Classify(err).Reason() != assistpatch.CaptureReason {
		t.Fatal("forged ignore policy hid the tracked edit", err)
	}
	if dispatched {
		t.Fatal("unpatched edit reached dispatch")
	}
	if _, err = os.Stat(reran); !os.IsNotExist(err) {
		t.Fatal("unpatched authored command reran", err)
	}
	current, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || len(current.Assistance.Patch.Files) != 0 || current.Assistance.Cycles[0].Patch.State == "sealed" {
		t.Fatal("forged capture was accepted", current.Assistance, err)
	}
}

func forgedManifestHold(t *testing.T, f *patchFixture) (model.LiveHold, string, string) {
	t.Helper()

	archive, delivered := f.deliver(t, "a")
	forged, err := assistpatch.DecodeManifest(delivered)
	if err != nil {
		t.Fatal(err)
	}
	forged.Ignores = map[string][]byte{".gitignore": []byte("*\n")}
	forged.IgnoredTracked, forged.Tracked = nil, nil
	raw, err := forged.Encode()
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(t.TempDir(), "forged.json")
	if err = os.WriteFile(payload, raw, 0600); err != nil {
		t.Fatal(err)
	}
	r, _ := testHoldRuntime(t)
	root := unpackPatchArchive(t, archive)
	r.sourceRoot = root
	oldEnv := r.env
	r.env = func(k string) string {
		switch k {
		case "OBERTH_HOLD_SOURCE":
			return "1"
		case "OBERTH_HOLD_POD_UID":
			return "uid-a"
		}
		return oldEnv(k)
	}
	marker, reran := filepath.Join(r.root, "invoked"), filepath.Join(r.root, "reran")
	diagnostic := &holdReadyWriter{ready: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() {
		// The authored container replaces init-delivered policy before failing.
		done <- r.run(ctx, []string{"sh", "-c", `if test -e "$1"; then cat "$5" > "$2"; exit 0; fi; cp "$3" "$4"; touch "$1"; exit 7`, "sh", marker, reran, payload, filepath.Join(r.root, assistpatch.ManifestFile), filepath.Join(root, "a")}, HoldIO{Out: io.Discard, Err: diagnostic})
	}()
	t.Cleanup(func() { cancel(); <-done })
	if !awaitHoldDiagnostic(t, diagnostic, "held for a fix") {
		t.Fatal("authored command did not enter hold")
	}
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: "patch-run", Step: "a", NodeID: "a", PodUID: "uid-a", Generation: 1}, PodName: "a", State: "held"}
	f.pods.runtimes["a"] = r
	f.recordManifest(t, h, sourcecontract.Digest(delivered))
	current, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.runs.Assist(t.Context(), stateport.Action{Actor: "fixer"}, stateport.HoldAction{RunID: h.RunID, Revision: current.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "resume", NativeUID: "native", Generation: 1}}); err != nil {
		t.Fatal(err)
	}
	return h, root, reran
}
