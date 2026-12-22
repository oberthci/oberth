package argojob

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestAssistPatchOmittedCTypes(t *testing.T) {
	for _, tc := range []struct {
		name, candidate string
		mode            int64
	}{
		{"symlink", "omitted", 0120000},
		{"gitlink", "omitted", 0160000},
		{"symlink parent", "omitted/file", 0120000},
		{"gitlink parent", "omitted/file", 0160000},
		{"omitted child", "dir", 0120000},
	} {
		t.Run(tc.name, func(t *testing.T) { checkOmittedCType(t, tc.mode, tc.candidate) })
	}
}

func checkOmittedCType(t *testing.T, mode int64, candidate string) {
	t.Helper()
	f := newPatchFixture(t)
	omitted := "omitted"
	if candidate == "dir" {
		omitted = "dir/link"
	}
	f.omitted = map[string]int64{omitted: mode}
	archive, manifest := f.deliver(t, "a")
	h, root := f.hold(t, "a", archive, manifest)
	p := filepath.Join(root, candidate)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("regular replacement\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err == nil || !strings.Contains(err.Error(), "patch file type unsupported") {
		t.Fatal("omitted C type accepted as a new regular file", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Assistance.Cycles[0].Patch.State != "blocked" {
		t.Fatal("unsupported C change sealed", r.Assistance)
	}
	o := f.pods.owners["a"]
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.rerun != nil || o.captured || o.closing {
		t.Fatal("unsupported C change dispatched or froze the hold")
	}
}

func TestAssistPatchIgnoredPreHoldBuildFiles(t *testing.T) {
	for _, kind := range []string{"binary", "size", "count", "bytes"} {
		t.Run(kind, func(t *testing.T) { checkIgnoredPreHoldBuildFiles(t, kind) })
	}
}

func TestAssistPatchDeclaredOutputFilesStayExcluded(t *testing.T) {
	f := newPatchFixture(t)
	h, root := f.hold(t, "a", f.base, nil)
	o := f.pods.owners["a"]
	previous := o.runtime.env
	o.runtime.env = func(key string) string {
		if key == "OBERTH_HOLD_EXCLUDES" {
			return `["result"]`
		}
		return previous(key)
	}
	if err := os.WriteFile(filepath.Join(root, "result"), []byte{0, 255}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("source fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("declared output blocked a source fix", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || !reflect.DeepEqual(r.Assistance.Patch.Files, []string{"a"}) {
		t.Fatal("declared output entered patch", r.Assistance.Patch, err)
	}
}

func checkIgnoredPreHoldBuildFiles(t *testing.T, kind string) {
	t.Helper()
	f := newPatchFixture(t)
	files := map[string]string{"a": "C a\n", "b": "C b\n", ".gitignore": "build/\n"}
	f.base = patchArchive(t, files)
	_, manifest := f.deliver(t, "a")
	count := 1
	if kind == "count" {
		count = assistpatch.MaxFiles + 1
	}
	if kind == "bytes" {
		count = 5
	}
	for i := 0; i < count; i++ {
		files[fmt.Sprintf("build/%03d", i)] = "pre-hold build output\n"
	}
	h, root := f.hold(t, "a", patchArchive(t, files), manifest)
	editIgnoredBuildOutputs(t, root, kind, count)
	if err := os.WriteFile(filepath.Join(root, "a"), []byte("source fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.fold(t, h); err != nil {
		t.Fatal("ignored pre-hold build output blocked source fix", err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || !reflect.DeepEqual(r.Assistance.Patch.Files, []string{"a"}) {
		t.Fatal("ignored build output entered patch", r.Assistance.Patch, err)
	}
}

func editIgnoredBuildOutputs(t *testing.T, root, kind string, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		value := "changed output\n"
		switch kind {
		case "binary":
			value = "\x00\xff"
		case "size":
			value = strings.Repeat("x", assistpatch.MaxFile+1)
		case "bytes":
			value = strings.Repeat("x", assistpatch.MaxFile)
		}
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("build/%03d", i)), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAssistPatchTrackedFilesIgnoreRules(t *testing.T) {
	f := newPatchFixture(t)
	f.base = patchArchive(t, map[string]string{"a": "C a\n", "b": "C b\n", ".gitignore": "build/\n", "build/tracked": "tracked C\n"})
	archive, manifest := f.deliver(t, "a")
	m, err := assistpatch.DecodeManifest(manifest)
	if err != nil || !reflect.DeepEqual(m.IgnoredTracked, []string{"build/tracked"}) {
		t.Fatal("C tracked inventory did not reach helper", m.IgnoredTracked, err)
	}
	h, root := f.hold(t, "a", archive, manifest)
	if err = os.WriteFile(filepath.Join(root, "build/tracked"), []byte("tracked fix\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "build/ignored"), []byte{0}, 0644); err != nil {
		t.Fatal(err)
	}
	if err = f.fold(t, h); err != nil {
		t.Fatal(err)
	}
	r, err := f.runs.Run(t.Context(), h.RunID)
	if err != nil || !reflect.DeepEqual(r.Assistance.Patch.Files, []string{"build/tracked"}) {
		t.Fatal("ignore rule hid a tracked source edit", r.Assistance.Patch, err)
	}
}

func TestAssistSnapshotDoesNotExtendExpiry(t *testing.T) {
	for _, elapsed := range []time.Duration{10 * time.Second, time.Minute, 2 * time.Minute} {
		t.Run(elapsed.String(), func(t *testing.T) {
			r, clock := testHoldRuntime(t)
			r.sourceRoot = t.TempDir()
			m, err := assistpatch.Empty().Manifest("run", "commit", "native", "uid").Encode()
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(r.root, assistpatch.ManifestFile), m, 0600); err != nil {
				t.Fatal(err)
			}
			previous := r.env
			r.env = func(key string) string {
				if key == "OBERTH_HOLD_SOURCE" {
					clock.advance(elapsed)
					return "1"
				}
				return previous(key)
			}
			var delay time.Duration
			r.after = func(d time.Duration) <-chan time.Time {
				delay = d
				clock.advance(d)
				timer := make(chan time.Time, 1)
				timer <- clock.Now()
				return timer
			}
			r.listener, err = r.listen(t.Context(), r.socket)
			if err != nil {
				t.Fatal(err)
			}
			defer r.listener.Close()
			r.server = &holdServer{}
			go r.serve(t.Context())
			code := r.hold(t.Context(), holdConfig{ttl: time.Minute, notice: time.Minute, uid: "uid"}, 7, io.Discard)
			// No server offers during the snapshot; it spends the shared hard cap.
			if want := max(0, 4*time.Hour-elapsed); code != 7 || delay != want {
				t.Fatalf("snapshot extended hold expiry: timer=%s, want %s, code=%d", delay, want, code)
			}
		})
	}
}
