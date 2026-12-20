package argojob

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func resumeLiveCheckout(t *testing.T, r holdRuntime, sha string, wire io.Reader) {
	t.Helper()
	for _, op := range []string{"stage-commit", "rerun"} {
		var diagnostic bytes.Buffer
		if rc := r.client(t.Context(), liveCheckoutArgs(op, sha, "1"), HoldIO{In: wire, Out: io.Discard, Err: &diagnostic}); rc != 0 {
			t.Fatal(op, rc, diagnostic.String())
		}
	}
}

// The server authorizes a Pod only with the manifest digest its delivery recorded.
func TestLiveCommitKeepsDeliveredCaptureAuthority(t *testing.T) {
	root, sha, wire := liveCheckoutFixture(t)
	r := liveCheckoutRuntime(t, root)
	r.command[2] += "; exit 7"
	base := strings.TrimSpace(string(indexGit(t, root, "rev-parse", "HEAD")))
	delivered := assistpatch.Empty()
	delivered.Ignores = map[string][]byte{".gitignore": []byte("ignored\n")}
	manifest, err := delivered.Manifest("run", base, "native", "uid").Encode()
	if err != nil {
		t.Fatal(err)
	}
	writeIndexFile(t, filepath.Join(r.root, assistpatch.ManifestFile), manifest)
	o, _ := startTestHoldOwner(t, r)
	resumeLiveCheckout(t, r, sha, wire)
	o.startAuthored(t.Context(), <-o.dispatch)
	if o.finishAuthored(t.Context(), <-o.completed) {
		t.Fatal("commit rerun did not rehold")
	}
	file := filepath.Join(root, "a.txt")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	writeIndexFile(t, file, []byte("live edit\n"))
	args := []string{"capture", "--pod-uid", "uid", "--generation", "2", "--operation-id", "patch-capture", "--manifest-digest", sourcecontract.Digest(manifest)}
	var out, diagnostic bytes.Buffer
	if rc := r.client(t.Context(), args, HoldIO{Out: &out, Err: &diagnostic}); rc != 0 || !strings.Contains(out.String(), "a.txt") {
		t.Fatal("a live edit after the failed commit cannot be captured", rc, diagnostic.String())
	}
}
