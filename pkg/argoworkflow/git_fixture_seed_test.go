package argoworkflow

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

func TestOwnGitFixtureSeedRoundTripAndColdRefill(t *testing.T) {
	for _, cold := range []bool{false, true} {
		t.Run(map[bool]string{false: "warm", true: "cold"}[cold], func(t *testing.T) {
			w := cacheSeedWorkflow(t, "build")
			dir := cacheSeedFixture(t)
			seed := filepath.Join(dir, "seed/git-fixtures/key/git")
			local := filepath.Join(dir, "cache/git-fixtures/key/git")
			writeGitFixtureSeed(t, seed, "old binary")
			if cold {
				if err := os.WriteFile(filepath.Join(dir, "cold-cache"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			runCacheSeedCommand(t, w, "cache-warm", dir)
			want := "old binary"
			if cold {
				want = ""
			}
			assertGitFixtureSeed(t, local, want)
			// Same-size corruption must be healed, including on an explicit cold run.
			writeGitFixtureSeed(t, local, "new binary")
			runCacheSeedCommand(t, w, "cache-save", dir)
			assertGitFixtureSeed(t, seed, "new binary")
		})
	}
}

func TestOwnGitFixtureCacheBoundToPrepare(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	leaf, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName("go-prepare"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range leaf.Container.Env {
		if value.Name == "CHECK_CACHE_DIR" && value.Value == "/cache" {
			return
		}
	}
	t.Fatal("fixture producer must use the run cache imported by cache-warm")
}

func writeGitFixtureSeed(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := testwait.WriteExecutable(path, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
}

func assertGitFixtureSeed(t *testing.T, path, want string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if want == "" {
		if !os.IsNotExist(err) {
			t.Fatal("cold run imported native fixtures", string(body), err)
		}
		return
	}
	if err != nil || string(body) != want {
		t.Fatal("native fixture seed differs", string(body), err)
	}
}
