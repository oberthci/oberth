package argojob_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
)

type restartPatchFixture struct {
	live          *liveResumeFixture
	executor      *argojob.Executor
	binding       sourcecontract.Binding
	archive       []byte
	manifest      assistpatch.Manifest
	recoveryCalls int
}

func restartPatch(t *testing.T) *restartPatchFixture {
	t.Helper()
	return restartPatchFiles(t, map[string]string{"fix": "C\n"}, map[string]string{"fix": "fixed\n"})
}

func restartPatchFiles(t *testing.T, before, fixed map[string]string) *restartPatchFixture {
	t.Helper()
	f := liveResume(t)
	p := &restartPatchFixture{live: f}
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, name := range assistpatch.Paths(before) {
		compositionOK(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0444, Typeflag: tar.TypeReg, Size: int64(len(before[name]))}))
		_, err := tw.Write([]byte(before[name]))
		compositionOK(t, err)
	}
	compositionOK(t, tw.Close())
	compositionOK(t, gz.Close())
	p.archive = b.Bytes()
	p.binding = sourcecontract.Binding{Descriptor: sourcecontract.Descriptor{Version: 1, Kind: sourcecontract.Main}, Revision: f.request.Binding.Revision}
	owner := f.config.Runs.(*statefake.Runs)
	r, err := owner.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for _, entry := range r.Admission.Plan.Entries {
		if entry.Path == f.request.Hold.Step {
			p.binding.Template = entry.Template
		}
	}
	r.Admission.SourceBindings = []sourcecontract.Binding{p.binding}
	sealed, err := json.Marshal(r.Admission)
	compositionOK(t, err)
	r.Admission = admissioncontract.PreparedView{}
	compositionOK(t, json.Unmarshal(sealed, &r.Admission))
	owner.SeedRun(r)
	f.config.AssistSource = func(context.Context, sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		tree := map[string]int64{}
		for name := range before {
			tree[name] = 0100644
		}
		return io.NopCloser(bytes.NewReader(p.archive)), tree, nil
	}
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		generation, id := frameIdentity(q.Command)
		switch q.Command[1] {
		case "capture":
			c := assistpatch.Capture{Changes: map[string]assistpatch.Change{}}
			for name, data := range fixed {
				c.Changes[name] = assistpatch.Change{Before: (assistpatch.File{Data: []byte(before[name])}).Stamp(), File: assistpatch.File{Data: []byte(data)}}
			}
			if err := json.NewEncoder(q.Out).Encode(c); err != nil {
				return err
			}
		case "unseal":
		case "rehydrate":
			p.recoveryCalls++
			rec := assistpatch.Recovery{Manifest: p.manifest, Files: map[string]assistpatch.File{}}
			for name, data := range fixed {
				rec.Files[name] = assistpatch.File{Data: []byte(data)}
			}
			if err := json.NewEncoder(q.Out).Encode(rec); err != nil {
				return err
			}
		default:
			return transport(ctx, q)
		}
		_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":\"exit\",\"code\":0,\"generation\":%d,\"operation_id\":%q}\n", generation, id)
		return err
	}
	p.executor = newTestExecutor(t, f.config)
	compositionOK(t, p.executor.HoldResume(t.Context(), f.request))
	return p
}
func (p *restartPatchFixture) delivery(t *testing.T, pod string) argojob.AssistDelivery {
	t.Helper()
	f := p.live
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	return argojob.AssistDelivery{AssistRequested: true, RunID: r.ID, Namespace: f.request.Binding.Workflow.Namespace, Workflow: f.request.Binding.Workflow.Name, UID: f.request.Binding.Workflow.UID, PodUID: pod}
}
func (p *restartPatchFixture) stage(t *testing.T, e *argojob.Executor) (argojob.AssistOverlay, error) {
	t.Helper()
	return e.AssistStage(t.Context(), p.delivery(t, p.live.request.Hold.PodUID), p.binding, io.NopCloser(bytes.NewReader(p.archive)))
}
func TestAssistOverlayRestartInTransit(t *testing.T) {
	p := restartPatch(t)
	stage, err := p.stage(t, newTestExecutor(t, p.live.config))
	if stage.Body != nil {
		defer stage.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "assist source unavailable") || !strings.Contains(err.Error(), assistpatch.UnavailableRemedy) {
		t.Fatal("restart silently delivered C after release", err)
	}
	if p.live.dispatches != 1 || p.recoveryCalls != 0 {
		t.Fatal("restart replayed or used a non-held Pod", p.live.dispatches, p.recoveryCalls)
	}
}
func TestAssistOverlayRehydrateHeldPod(t *testing.T) {
	p := restartPatch(t)
	stage, err := p.stage(t, p.executor)
	compositionOK(t, err)
	_, err = io.Copy(io.Discard, stage.Body)
	compositionOK(t, err)
	compositionOK(t, stage.Body.Close())
	p.manifest, err = assistpatch.DecodeManifest(stage.Manifest)
	compositionOK(t, err)
	p.live.accepted = false // A live held consumer received this exact overlay.
	recovered, err := p.stage(t, newTestExecutor(t, p.live.config))
	compositionOK(t, err)
	defer recovered.Body.Close()
	gz, err := gzip.NewReader(recovered.Body)
	compositionOK(t, err)
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	compositionOK(t, err)
	b, err := io.ReadAll(tr)
	compositionOK(t, err)
	if h.Name != "fix" || string(b) != "fixed\n" || p.recoveryCalls != 1 || p.live.dispatches != 1 {
		t.Fatal("held manifest did not reconstruct overlay without replay", h.Name, string(b), p.recoveryCalls, p.live.dispatches)
	}
	for name, change := range map[string]func(*assistpatch.Manifest){"run": func(m *assistpatch.Manifest) { m.Run = "other" },
		"commit": func(m *assistpatch.Manifest) { m.Commit = strings.Repeat("f", 40) }, "native": func(m *assistpatch.Manifest) { m.NativeUID = "replacement" }, "pod": func(m *assistpatch.Manifest) { m.PodUID = "replacement" }, "version": func(m *assistpatch.Manifest) { m.Version++ }, "patch": func(m *assistpatch.Manifest) { m.Patch = strings.Repeat("f", 64) }, "chain": func(m *assistpatch.Manifest) { m.Chain = strings.Repeat("f", 64) }, "files": func(m *assistpatch.Manifest) { m.Files = map[string]assistpatch.Stamp{} }} {
		t.Run(name, func(t *testing.T) {
			original := p.manifest
			change(&p.manifest)
			bad, err := p.stage(t, newTestExecutor(t, p.live.config))
			_ = bad.Body.Close()
			p.manifest = original
			if err == nil {
				t.Fatal("unverified held manifest reconstructed overlay")
			}
		})
	}
}
