package argojob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

type policyPressureCase struct {
	reservations, reads int
	backendCapacity     bool
}

func TestFreshAssistPolicyRetriesCapacityPressure(t *testing.T) {
	for name, c := range map[string]policyPressureCase{
		"one-reservation":         {reservations: 1, reads: 1},
		"full-work-reservations":  {reservations: assistpatch.MemoryBytes / assistpatch.WorkBytes, reads: 2},
		"source-capacity-refusal": {reservations: 1, reads: 2, backendCapacity: true},
	} {
		t.Run(name, func(t *testing.T) { checkFreshPolicyPressure(t, c) })
	}
}

func checkFreshPolicyPressure(t *testing.T, c policyPressureCase) {
	t.Helper()
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "C a\n", ".gitignore": "cache/\n"})
	source, reads := f.e.config.AssistSource, 0
	f.e.config.AssistSource = func(ctx context.Context, b sourcecontract.Binding) (io.ReadCloser, map[string]int64, error) {
		reads++
		if c.backendCapacity && reads == 1 {
			return nil, nil, assistpatch.Refuse(assistpatch.CapacityReason)
		}
		return source(ctx, b)
	}
	release := reservePolicyWork(t, f.e.patches, c.reservations)
	body, manifest := f.deliver(t, "first")
	if !bytes.Equal(body, f.base) {
		t.Fatal("cache pressure changed sealed source")
	}
	if c.backendCapacity && len(manifest) != 0 {
		t.Fatal("failed policy preparation enabled capture")
	}
	release()
	archive, manifest := f.deliver(t, "a")
	checkFreshAssistPolicyManifest(t, manifest, "a")
	_, cached := f.deliver(t, "cached")
	checkFreshAssistPolicyManifest(t, cached, "cached")
	if reads != c.reads {
		t.Fatal("capacity refusal stayed cached or successful policy was unpacked again", reads, c.reads)
	}
	h, root := f.hold(t, "a", archive, manifest)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("reviewable fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("recovered policy could not capture a tracked edit", err)
	}
	current, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || current.Assistance.Patch.State != "sealed" || len(current.Assistance.Patch.Files) != 1 {
		t.Fatal("recovered capture was not sealed", current.Assistance, err)
	}
}

func reservePolicyWork(t *testing.T, m *assistpatch.Memory, count int) func() {
	t.Helper()
	unpin := pinPolicyRemainder(t, m, count)
	entered, release, done := make(chan struct{}, count), make(chan struct{}), make(chan error, count)
	for i := range count {
		go func() {
			done <- m.With(t.Context(), string(rune('A'+i)), func(*assistpatch.State, bool) error {
				entered <- struct{}{}
				<-release
				return context.Canceled
			})
		}()
		<-entered
	}
	var once sync.Once
	finish := func() {
		once.Do(func() {
			close(release)
			for range count {
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Error("patch reservation did not release", err)
				}
			}
			unpin()
		})
	}
	t.Cleanup(finish)
	return finish
}

func pinPolicyRemainder(t *testing.T, m *assistpatch.Memory, count int) func() {
	t.Helper()
	remaining := assistpatch.MemoryBytes - count*assistpatch.WorkBytes
	header := (assistpatch.State{}).Size()
	if count != assistpatch.MemoryBytes/assistpatch.WorkBytes || remaining < header {
		return func() {}
	}
	// Model other pinned deliveries so the full-pressure case fills the cap.
	release, err := m.Pin(assistpatch.State{Patch: make([]byte, remaining-header)})
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestAssistCapacityPolicyRefusalRemainsTransient(t *testing.T) {
	if fixedAssistPolicyRefusal(assistpatch.Refuse(assistpatch.CapacityReason)) {
		t.Fatal("shared capacity refusal was classified as a permanent policy failure")
	}
}
