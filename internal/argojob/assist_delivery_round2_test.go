package argojob

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type deliveryGateContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *deliveryGateContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestFreshAssistDeliveryWaitsForSealing(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "b", f.base, nil)
	w := passedPatchWorkflow(t, f)
	w.UID = "native"
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("sealed v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var reads atomic.Int32
	source := f.e.config.AssistSource
	f.e.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		if reads.Add(1) == 1 {
			close(entered)
			<-release
		}
		return source(ctx, b)
	}
	sealed := make(chan error, 1)
	go func() {
		sealed <- f.e.foldHeldPatch(t.Context(), HoldResumeRequest{Binding: f.binding, Hold: h}, w)
	}()
	<-entered // Capture finished, but the durable chain head is still v0.
	ctx := &deliveryGateContext{Context: t.Context(), waiting: make(chan struct{})}
	type result struct {
		stage AssistOverlay
		err   error
	}
	delivered := make(chan result, 1)
	go func() {
		stage, err := f.e.AssistStage(ctx, AssistDelivery{RunID: h.RunID, Namespace: "runs", Workflow: "workflow", UID: "native", PodUID: "uid-future", AssistRequested: true}, f.b, io.NopCloser(bytes.NewReader(f.base)))
		delivered <- result{stage, err}
	}()
	select {
	case <-ctx.waiting:
	case got := <-delivered:
		close(release)
		<-sealed
		_ = got.stage.Body.Close()
		t.Fatal("delivery escaped the sealing gate", got.err)
	}
	close(release)
	if err := <-sealed; err != nil {
		t.Fatal(err)
	}
	got := <-delivered
	if got.err != nil {
		t.Fatal(got.err)
	}
	defer got.stage.Body.Close()
	checkSealedAssistDelivery(t, got.stage)
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || slices.Contains(r.Origin.PrePatchInFlight, "future") || slices.Contains(r.Origin.PrePatchInFlight, h.Step) {
		t.Fatal("fresh delivery or held rerun was marked pre-patch in flight", r.Origin, err)
	}
}

func checkSealedAssistDelivery(t *testing.T, stage AssistOverlay) {
	t.Helper()
	manifest, err := assistpatch.DecodeManifest(stage.Manifest)
	if err != nil || manifest.Version != 1 || manifest.Files["a"].Digest != sourcecontract.Digest([]byte("sealed v1\n")) {
		t.Fatal("delivery starting during sealing received unflagged v0", manifest, err)
	}
	body, err := io.ReadAll(stage.Body)
	if err != nil {
		t.Fatal(err)
	}
	path := unpackPatchArchive(t, body)
	edit, err := os.ReadFile(filepath.Join(path, "a"))
	if err != nil || string(edit) != "sealed v1\n" {
		t.Fatal("manifest version and delivered source differ", string(edit), err)
	}
}

func TestFreshAssistPolicyReadOncePerRun(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "policy", true: "failed policy"}[failed], func(t *testing.T) {
			checkFreshAssistPolicyReads(t, failed)
		})
	}
}

func checkFreshAssistPolicyReads(t *testing.T, failed bool) {
	t.Helper()
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "C a\n", ".gitignore": "cache/\n"})
	if failed {
		f.base = patchArchive(t, map[string]string{".gitignore": strings.Repeat("x", assistpatch.MaxManifest/2+1)})
	}
	source, reads := f.e.config.AssistSource, 0
	f.e.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		reads++
		return source(ctx, b)
	}
	for _, pod := range []string{"a", "b", "c"} {
		body, manifest := f.deliver(t, pod)
		if !bytes.Equal(body, f.base) {
			t.Fatal("policy cache changed sealed source")
		}
		if failed {
			if len(manifest) != 0 {
				t.Fatal("failed policy enabled capture")
			}
			continue
		}
		checkFreshAssistPolicyManifest(t, manifest, pod)
	}
	if reads != 1 {
		t.Fatal("fresh deliveries unpacked source more than once", reads)
	}
}

func checkFreshAssistPolicyManifest(t *testing.T, manifest []byte, pod string) {
	t.Helper()
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || m.PodUID != "uid-"+pod || string(m.Ignores[".gitignore"]) != "cache/\n" {
		t.Fatal("cached policy lost delivery identity or ignore rules", m, err)
	}
}
