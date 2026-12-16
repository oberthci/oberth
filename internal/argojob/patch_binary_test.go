package argojob

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func repairGzip(t *testing.T) []byte {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	data := make([]byte, 20<<10)
	for i := range data {
		data[i] = byte(r.UintN(256))
	}
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	t.Logf("repair gzip: %d bytes", out.Len())
	return out.Bytes()
}

func TestHeldBinaryRepairExecAndRestart(t *testing.T) {
	for _, kind := range []string{"add", "replace"} {
		t.Run(kind, func(t *testing.T) {
			checkHeldBinaryExec(t, kind)
		})
	}
}

func TestHeldBinarySubmissionRerun(t *testing.T) {
	f := newPatchFixture(t)
	blob := repairGzip(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	o.mu.Lock()
	o.config.patchOnly = true
	o.unlock()
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	r.Admission.Plan.Entries[0].HoldPatchOnly = "shared storage"
	f.runs.SeedRun(r)
	patch, err := assistpatch.Diff(nil, map[string]assistpatch.File{"fixture.gz": {Data: blob}})
	if err != nil {
		t.Fatal(err)
	}
	request := HoldResumeRequest{Binding: f.binding, Hold: h, Patch: string(patch)}
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "leaf"}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{h.NodeID: {TemplateName: "leaf"}}}}
	if err := f.e.foldHeldPatch(t.Context(), request, w); err != nil {
		t.Fatal(err)
	}
	var read bytes.Buffer
	o.runtime.command = []string{"cat", filepath.Join(root, "fixture.gz")}
	o.runtime.streams = HoldIO{Out: &read, Err: io.Discard}
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: h.PodUID, Generation: 1, OperationID: "resume", Op: "rerun"})
	if frame.Type != "rerunning" {
		t.Fatal(frame)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	result := <-o.completed
	if result.code != 0 || !o.finishAuthored(t.Context(), result) || !bytes.Equal(read.Bytes(), blob) {
		t.Fatal("authored rerun changed binary repair", result.code)
	}
}

func TestHeldBinaryFileBoundLine(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	path := filepath.Join(root, "fixture.gz")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, assistpatch.MaxFile+1); err != nil {
		t.Fatal(err)
	}
	err := f.fold(t, h)
	p := publicerr.Classify(err)
	want := fmt.Sprintf("\"fixture.gz\": %d bytes; limit %d bytes.", assistpatch.MaxFile+1, assistpatch.MaxFile)
	if err == nil || p.Reason() != assistpatch.FileBoundsReason || p.Detail != want || strings.ContainsAny(p.Detail, "\r\n") {
		t.Fatal("over-limit binary refusal changed", err)
	}
}

func checkHeldBinaryExec(t *testing.T, kind string) {
	t.Helper()
	f := newPatchFixture(t)
	blob := repairGzip(t)
	if kind == "replace" {
		f.base = patchArchive(t, map[string]string{"a": "C a\n", "b": "C b\n", "fixture.gz": "\x00old gzip"})
	}
	f.e.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "checkpoints"))
	h, root := f.hold(t, "a", f.base, nil)
	runtime := f.pods.runtimes["a"]
	path := filepath.Join(root, "fixture.gz")
	var diagnostic bytes.Buffer
	args := append(holdOperation(h, "exec", "write-gzip")[1:], "--stdin", "true", "--", "sh", "-c", `base64 -d > "$1"`, "sh", path)
	code := runtime.client(t.Context(), args, HoldIO{In: strings.NewReader(base64.StdEncoding.EncodeToString(blob)), Out: io.Discard, Err: &diagnostic})
	if code != 0 {
		t.Fatal("held write failed", code, diagnostic.String())
	}
	var read bytes.Buffer
	args = append(holdOperation(h, "exec", "read-gzip")[1:], "--", "cat", path)
	if code := runtime.client(t.Context(), args, HoldIO{Out: &read, Err: &diagnostic}); code != 0 || !bytes.Equal(read.Bytes(), blob) {
		t.Fatal("later held command changed gzip", code, diagnostic.String())
	}
	preview := lastHeldPatchCopy(t, f, h)
	if !bytes.Contains(preview, []byte("GIT binary patch\n")) {
		t.Fatal("preview lacks binary patch")
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	checkBinaryRestart(t, f, preview, blob)
}

func checkBinaryRestart(t *testing.T, f *patchFixture, preview, blob []byte) {
	t.Helper()

	f.e = newTestExecutor(t, f.e.config)
	archive, manifest := f.deliver(t, "b")
	later, delivered := f.hold(t, "b", archive, manifest)
	got, err := os.ReadFile(filepath.Join(delivered, "fixture.gz"))
	if err != nil || !bytes.Equal(got, blob) {
		t.Fatal("restart lost binary repair", err)
	}
	var recovery assistpatch.Recovery
	if err := f.e.patchRPC(t.Context(), later, "rehydrate", &recovery); err != nil || !recovery.Valid() || !bytes.Equal(recovery.Files["fixture.gz"].Data, blob) {
		t.Fatal("binary recovery changed", err)
	}
	r, err := f.runs.Run(t.Context(), "patch-run")
	if err != nil {
		t.Fatal(err)
	}
	r.Status, r.FinishedAt = stepmodel.RunPassed, new(f.e.config.Now())
	f.runs.SeedRun(r)
	page, err := f.e.RunPatch(t.Context(), f.binding, assistpatch.ReadRequest{})
	if err != nil || page.Patch != string(preview) {
		t.Fatal("run_patch lost binary repair", err)
	}
}
