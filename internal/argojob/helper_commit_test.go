package argojob

import (
	"bytes"
	"context"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func TestLiveCommitRerunUsesCommittedTree(t *testing.T) {
	root, sha, wire := liveCheckoutFixture(t)
	r := liveCheckoutRuntime(t, root)
	o, _ := startTestHoldOwner(t, r)
	var errOut bytes.Buffer
	// Read and stage via the real helper socket. Stage alone leaves the
	// original checkout and fails the exact command the hold will rerun.
	rc := r.client(t.Context(), liveCheckoutArgs("stage-commit", sha, "1"), HoldIO{In: wire, Out: io.Discard, Err: &errOut})
	if rc != 0 || !strings.Contains(errOut.String(), `"t":"exit"`) {
		t.Fatal("stage checkout", rc, errOut.String())
	}
	if got := strings.TrimSpace(string(indexGit(t, root, "show", "HEAD:a.txt"))); got != "before" {
		t.Fatal("stage replaced the working checkout", got)
	}
	writeIndexFile(t, filepath.Join(root, "a.txt"), []byte("distracting Pod edits\n"))
	writeIndexFile(t, filepath.Join(root, "pod-only.txt"), []byte("extra file\n"))
	assertLiveCommitDispatch(t, r, o, sha)
}

func assertLiveCommitDispatch(t *testing.T, r holdRuntime, o *holdOwner, sha string) {
	t.Helper()
	var errOut bytes.Buffer
	if rc := r.client(t.Context(), liveCheckoutArgs("rerun", sha, "1"), HoldIO{Out: io.Discard, Err: &errOut}); rc != 0 {
		t.Fatal("resume", rc, errOut.String())
	}
	pending := <-o.dispatch
	o.startAuthored(t.Context(), pending)
	result := <-o.completed
	if result.code != 0 || !o.finishAuthored(t.Context(), result) {
		t.Fatal("the authored command did not see committed HEAD and index", result)
	}
	errOut.Reset()
	if rc := r.client(t.Context(), liveCheckoutArgs("rerun", sha, "1"), HoldIO{Out: io.Discard, Err: &errOut}); rc != 0 || len(o.dispatch) != 0 || !strings.Contains(errOut.String(), `"t":"result"`) {
		t.Fatal("duplicate did not reuse native receipt", rc, errOut.String())
	}
}

func TestLiveCommitStageCannotLaunchAfterReleaseOrExpiry(t *testing.T) {
	for _, outcome := range []string{"release", "expiry", "generation changed", "different fix", "different operation", "input changed", "unprivileged peer"} {
		t.Run(outcome, func(t *testing.T) {
			checkClosedCommitStage(t, outcome)
		})
	}
}

func checkClosedCommitStage(t *testing.T, outcome string) {
	t.Helper()
	root, sha, wire := liveCheckoutFixture(t)
	r := liveCheckoutRuntime(t, root)
	r.env = func(key string) string {
		if key == "OBERTH_HOLD_INPUTS" {
			return `{"input":"` + filepath.Join(filepath.Dir(root), "input") + `"}`
		}
		return liveCheckoutEnv(key)
	}
	input := filepath.Join(filepath.Dir(root), "input")
	writeIndexFile(t, input, []byte("input\n"))
	clock := newHoldTestClock()
	r.now = clock.Now
	var trusted atomic.Bool
	trusted.Store(true)
	r.rerunPeer = func(net.Conn) bool { return trusted.Load() }
	o, _ := startTestHoldOwner(t, r)
	var diagnostic bytes.Buffer
	if rc := r.client(t.Context(), liveCheckoutArgs("stage-commit", sha, "1"), HoldIO{In: wire, Out: io.Discard, Err: &diagnostic}); rc != 0 {
		t.Fatal(rc, diagnostic.String())
	}
	generation, operation, fix := "1", "cycle-1", sha
	switch outcome {
	case "release":
		release := []string{"release", "--pod-uid", "uid", "--generation", "1", "--operation-id", "release"}
		_ = r.client(t.Context(), release, HoldIO{Out: io.Discard, Err: io.Discard})
	case "expiry":
		clock.advance(21 * time.Minute)
	case "generation changed":
		generation = "2"
	case "different fix":
		fix = strings.Repeat("b", 40)
	case "different operation":
		operation = "cycle-2"
	case "input changed":
		writeIndexFile(t, input, []byte("changed\n"))
	case "unprivileged peer":
		trusted.Store(false)
	}
	diagnostic.Reset()
	words := liveCheckoutArgs("rerun", fix, generation)
	words[6] = operation
	rc := r.client(t.Context(), words, HoldIO{Out: io.Discard, Err: &diagnostic})
	if rc == 0 || len(o.dispatch) != 0 {
		t.Fatal("refused dispatch launched", outcome, rc, diagnostic.String())
	}
	requireFirstCommit(t, root)
}

func requireFirstCommit(t *testing.T, root string) {
	t.Helper()
	if body := strings.TrimSpace(string(indexGit(t, root, "show", "HEAD:a.txt"))); body != "before" {
		t.Fatal("refused dispatch changed the native checkout", body)
	}
}

func TestLiveCommitCheckoutRestoresOriginalAfterFailedSwitch(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	old := filepath.Join(dir, "a")
	writeIndexFile(t, old, []byte("before"))
	if err = os.MkdirAll(filepath.Join(dir, "stage/new"), 0700); err != nil {
		t.Fatal(err)
	}
	writeIndexFile(t, filepath.Join(dir, "stage/new/a"), []byte("after"))
	if broken, err := switchCheckout(t.Context(), checkoutMove{root: root, names: []string{"a"}, from: ".", to: "stage/old"}, checkoutMove{root: root, names: []string{"a", "missing"}, from: "stage/new", to: "."}); broken || err == nil {
		t.Fatal("expected a recoverable partial install", broken, err)
	}
	body, err := os.ReadFile(old)
	if err != nil || string(body) != "before" {
		t.Fatal("partial install discarded the original", string(body), err)
	}
}

func liveCheckoutFixture(t *testing.T) (string, string, io.Reader) {
	t.Helper()
	return liveCheckoutExtraFixture(t, nil)
}

func liveCheckoutExtraFixture(t *testing.T, extra map[string]string) (string, string, io.Reader) {
	t.Helper()
	root := indexRepository(t, "sha1")
	writeCheckoutExtras(t, root, extra)
	b := strings.TrimSpace(string(indexGit(t, root, "rev-parse", "HEAD")))
	writeIndexFile(t, filepath.Join(root, "a.txt"), []byte("passes\n"))
	indexGit(t, root, "add", "a.txt")
	indexGit(t, root, "commit", "-m", "committed fix")
	sha := strings.TrimSpace(string(indexGit(t, root, "rev-parse", "HEAD")))
	indexGit(t, root, "checkout", "--detach", sha)
	files := map[string]string{"a.txt": "passes\n"}
	maps.Copy(files, extra)
	err := filepath.WalkDir(filepath.Join(root, ".git"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == ".git/HEAD" || rel == ".git/index" || strings.HasPrefix(rel, ".git/objects/") || strings.HasPrefix(rel, ".git/refs/") {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[rel] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	indexGit(t, root, "checkout", "--detach", b)
	manifest, err := assistpatch.Empty().Manifest("run", b, "native", "uid").Encode()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := commitArchivePayload(t.Context(), bytes.NewReader(patchArchive(t, files)), manifest)
	if err != nil {
		t.Fatal(err)
	}
	return root, sha, wire
}

func liveCheckoutRuntime(t *testing.T, root string) holdRuntime {
	t.Helper()
	r, _ := testHoldCommandRuntime(t)
	r.sourceRoot, r.cwd, r.env = root, root, liveCheckoutEnv
	r.submittedRoot = submittedTestRoot(t, root)
	r.command = []string{"sh", "-ec", `test "$(git show HEAD:a.txt)" = passes; test "$(git show :a.txt)" = passes; test ! -e pod-only.txt`}
	r.commandEnv = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	r.streams = HoldIO{Out: io.Discard, Err: io.Discard}
	r.quiesce = func(context.Context) error { return nil }
	return r
}

func liveCheckoutEnv(key string) string {
	return map[string]string{"OBERTH_HOLD_ATTEMPT": "0", "OBERTH_HOLD_LIMIT": "0", "OBERTH_HOLD_TTL": "1200", "OBERTH_HOLD_NOTICE_TTL": "1200", "OBERTH_HOLD_POD_UID": "uid", "OBERTH_HOLD_PROTOCOL": "3", "OBERTH_HOLD_SOURCE": "1"}[key]
}

func liveCheckoutArgs(op, sha, generation string) []string {
	return []string{op, "--pod-uid", "uid", "--generation", generation, "--operation-id", "cycle-1", "--fix-sha", sha}
}

func TestLiveCommitFailureReholdsAtNewBaseline(t *testing.T) {
	root, sha, wire := liveCheckoutFixture(t)
	r := liveCheckoutRuntime(t, root)
	r.command[2] += "; exit 7"
	o, _ := startTestHoldOwner(t, r)
	if rc := r.client(t.Context(), liveCheckoutArgs("stage-commit", sha, "1"), HoldIO{In: wire, Out: io.Discard, Err: io.Discard}); rc != 0 {
		t.Fatal("stage", rc)
	}
	if rc := r.client(t.Context(), liveCheckoutArgs("rerun", sha, "1"), HoldIO{Out: io.Discard, Err: io.Discard}); rc != 0 {
		t.Fatal("rerun", rc)
	}
	o.startAuthored(t.Context(), <-o.dispatch)
	result := <-o.completed
	if result.code != 7 || o.finishAuthored(t.Context(), result) {
		t.Fatal("commit rerun did not rehold", result)
	}
	head := strings.TrimSpace(string(indexGit(t, root, "rev-parse", "HEAD")))
	if o.generation != 2 || head != sha || o.gitIndex == nil || o.stagedCommit != nil {
		t.Fatal("rehold lost the installed baseline", o.generation, head, o.gitIndex == nil)
	}
}

func writeCheckoutExtras(t *testing.T, root string, extra map[string]string) {
	t.Helper()
	for name, data := range extra {
		writeIndexFile(t, filepath.Join(root, name), []byte(data))
	}
	if len(extra) > 0 {
		indexGit(t, root, "add", ".")
		indexGit(t, root, "commit", "-m", "large source fixture")
	}
}
