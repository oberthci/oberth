package argojob

import (
	"bytes"
	"io"
	"math/rand"
	"testing"
)

func TestLiveCommitLargeArchive(t *testing.T) {
	padding := make([]byte, 14<<20)
	_, _ = rand.New(rand.NewSource(1)).Read(padding)
	for _, only := range []bool{false, true} {
		t.Run(map[bool]string{false: "exec", true: "patch-only"}[only], func(t *testing.T) {
			checkLargeCommitArchive(t, only, padding)
		})
	}
}

func TestPatchOnlyHelperExecRefusalRecord(t *testing.T) {
	r, _ := testHoldCommandRuntime(t)
	env := r.env
	r.env = func(k string) string {
		if k == "OBERTH_HOLD_PATCH_ONLY" {
			return "1"
		}
		return env(k)
	}
	startTestHoldOwner(t, r)
	var diagnostic bytes.Buffer
	rc := r.client(t.Context(), []string{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "inspect", "--", "true"}, HoldIO{Out: io.Discard, Err: &diagnostic})
	if rc != 120 || !bytes.Contains(diagnostic.Bytes(), []byte(`"patch_only":true`)) {
		t.Fatal(rc, diagnostic.String())
	}
}

func checkLargeCommitArchive(t *testing.T, only bool, padding []byte) {
	t.Helper()
	root, sha, wire := liveCheckoutExtraFixture(t, map[string]string{"payload.bin": string(padding)})
	var header commitArchiveHeader
	if err := readHoldFrame(wire, &header); err != nil {
		t.Fatal(err)
	}
	if header.Bytes < 14<<20 {
		t.Fatal("archive too small", header.Bytes)
	}
	t.Logf("archive bytes: %d", header.Bytes)
	var framed bytes.Buffer
	if err := writeHoldFrame(&framed, header); err != nil {
		t.Fatal(err)
	}
	r := liveCheckoutRuntime(t, root)
	env := r.env
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_PATCH_ONLY" && only {
			return "1"
		}
		return env(key)
	}
	o, _ := startTestHoldOwner(t, r)
	if o.patchOnly() != only {
		t.Fatal("wrong hold capability")
	}
	var diagnostic bytes.Buffer
	if rc := r.client(t.Context(), liveCheckoutArgs("stage-commit", sha, "1"), HoldIO{In: io.MultiReader(&framed, wire), Out: io.Discard, Err: &diagnostic}); rc != 0 {
		t.Fatal("stage", rc, diagnostic.String())
	}
	assertLiveCommitDispatch(t, r, o, sha)
}
