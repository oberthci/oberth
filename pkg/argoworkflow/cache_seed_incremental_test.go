package argoworkflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
)

func assertSeedOrdering(t *testing.T, w *wf.Workflow, file string) {
	t.Helper()
	dag := w.GetTemplateByName(w.Spec.Entrypoint).DAG
	want := "release-bytes-build.Succeeded"
	if file == "build" {
		if dag.FailFast != nil && !*dag.FailFast {
			t.Error("the build must stop on failure")
		}
		want += " && go-tests-pass-with-race.Succeeded && store-check.Succeeded && lint-and-guards-pass.Succeeded && policy-names-pass.Succeeded"
	}
	for _, task := range dag.Tasks {
		if task.Name == "prepare-base" && task.Depends != "cache-warm.Succeeded" {
			t.Fatal("Go writers must wait for module and build seeds", task)
		}
		if task.Name == "cache-save" && task.Depends != want {
			t.Fatalf("cache-save depends on %q, want %q", task.Depends, want)
		}
	}
}

func TestOwnBuildSeedRevision(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	dir := cacheSeedFixture(t)
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet")
	t.Setenv("GIT_DIR", filepath.Join(repo, ".git"))
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "seed")
	sha := git("rev-parse", "HEAD")
	assertBuildSeedLine(t, runCacheSeedCommand(t, w, "cache-warm", dir), "unknown")
	runCacheSeedCommand(t, w, "cache-save", dir)
	revision := filepath.Join(dir, "seed/build.revision")
	body, err := os.ReadFile(revision)
	if err != nil || string(body) != sha+" test-run\n" {
		t.Fatalf("build.revision = %q, %v", body, err)
	}
	assertBuildSeedLine(t, runCacheSeedCommand(t, w, "cache-warm", dir), "Go seed from "+sha+" (test-run), 0 commits behind")
	git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--quiet", "--allow-empty", "-m", "next")
	assertBuildSeedLine(t, runCacheSeedCommand(t, w, "cache-warm", dir), "Go seed from "+sha+" (test-run), 1 commits behind")
	newer := git("rev-parse", "HEAD")
	runCacheSeedCommand(t, w, "cache-save", dir)
	git("checkout", "--quiet", "--detach", sha)
	assertBuildSeedLine(t, runCacheSeedCommand(t, w, "cache-warm", dir), "Go seed from "+newer+" (test-run), newer than this commit")
	if err := os.WriteFile(revision, []byte(strings.Repeat("0", len(sha))+" test-run\n"), 0600); err != nil {
		t.Fatal(err)
	}
	assertBuildSeedLine(t, runCacheSeedCommand(t, w, "cache-warm", dir), "unknown")
}

func assertBuildSeedLine(t *testing.T, log, want string) {
	t.Helper()
	var lines []string
	for _, line := range strings.Split(log, "\n") {
		if line == "unknown" || strings.HasPrefix(line, "Go seed from ") {
			lines = append(lines, line)
		}
	}
	if !slices.Equal(lines, []string{want}) {
		t.Fatalf("seed age lines = %q, want %q\n%s", lines, want, log)
	}
}

func TestCacheSeedCopiesOnlyNewOrResizedEntries(t *testing.T) {
	dir := incrementalSeedFixture(t)
	for _, entry := range []struct{ path, body string }{
		{"source/same-a", "same"}, {"destination/same-a", "same"},
		{"source/resized-d", "replacement"}, {"destination/resized-d", "old"},
		{"source/new-d", strings.Repeat("n", 1<<20)},
	} {
		writeIncrementalSeed(t, dir, entry.path, entry.body)
	}
	kept, err := os.Stat(filepath.Join(dir, "destination/same-a"))
	if err != nil {
		t.Fatal(err)
	}
	setIncrementalSeedAge(t, dir, "source/same-a", 1_699_999_000)
	setIncrementalSeedAge(t, dir, "destination/same-a", 1_699_800_000)
	output := runIncrementalSeed(t, dir)
	after, err := os.Stat(filepath.Join(dir, "destination/same-a"))
	if err != nil || !os.SameFile(kept, after) {
		t.Fatal("same-size entry was copied", err)
	}
	if after.ModTime().Unix() != 1_699_999_000 {
		t.Fatal("newer last-use time was lost", after.ModTime())
	}
	for _, name := range []string{"resized-d", "new-d"} {
		want, err := os.ReadFile(filepath.Join(dir, "source", name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "destination", name))
		if err != nil || string(got) != string(want) {
			t.Fatal("missing new or resized entry", name, err)
		}
	}
	if !regexp.MustCompile(`^files copied: 2, files skipped: 1, MiB: 1\.000, seconds: [0-9]+\.[0-9]{3}\n$`).MatchString(output) {
		t.Fatal("copy statistics do not describe the transfer", output)
	}
	if again := runIncrementalSeed(t, dir); !strings.Contains(again, "files copied: 0, files skipped: 3, MiB: 0.000, seconds:") {
		t.Fatal("unchanged copy moved cache bytes", again)
	}
}

func TestCacheSeedRetainsOtherBuildsAndLatestUse(t *testing.T) {
	dir := incrementalSeedFixture(t)
	for _, path := range []string{"source/shared-a", "destination/shared-a", "destination/other-d", "source/00/tool-d/tool", "destination/00/tool-d/tool"} {
		writeIncrementalSeed(t, dir, path, "complete")
	}
	setIncrementalSeedAge(t, dir, "source/shared-a", 1_699_990_000)
	setIncrementalSeedAge(t, dir, "destination/shared-a", 1_699_999_000)
	setIncrementalSeedAge(t, dir, "source/00/tool-d", 1_699_990_000)
	setIncrementalSeedAge(t, dir, "destination/00/tool-d", 1_699_999_000)
	runIncrementalSeed(t, dir)
	for _, path := range []string{"destination/shared-a", "destination/00/tool-d"} {
		info, err := os.Stat(filepath.Join(dir, path))
		if err != nil || info.ModTime().Unix() != 1_699_999_000 {
			t.Fatal("older build rolled back another build's last use", path, info, err)
		}
	}
	if body, err := os.ReadFile(filepath.Join(dir, "destination/other-d")); err != nil || string(body) != "complete" {
		t.Fatal("save discarded another build's recent entry", err)
	}
}

func TestCacheSeedExpiresAfter48Hours(t *testing.T) {
	dir := incrementalSeedFixture(t)
	const cutoff = 1_700_000_000 - 48*60*60
	for _, root := range []string{"source", "destination"} {
		for _, entry := range []struct {
			name string
			age  int64
		}{
			{"old-a", cutoff - 1}, {"boundary-a", cutoff}, {"recent-a", cutoff + 1},
			{"00/old-d/tool", cutoff + 1}, {"00/used-d/tool", cutoff - 1},
		} {
			path := root + "/" + entry.name
			writeIncrementalSeed(t, dir, path, "complete")
			setIncrementalSeedAge(t, dir, path, entry.age)
		}
		setIncrementalSeedAge(t, dir, root+"/00/old-d", cutoff-1)
		setIncrementalSeedAge(t, dir, root+"/00/used-d", cutoff+1)
	}
	// Exercise both source filtering and destination pruning.
	writeIncrementalSeed(t, dir, "source/only-old-d", "unused")
	setIncrementalSeedAge(t, dir, "source/only-old-d", cutoff-1)
	writeIncrementalSeed(t, dir, "source/only-boundary-a", "boundary")
	setIncrementalSeedAge(t, dir, "source/only-boundary-a", cutoff)
	writeIncrementalSeed(t, dir, "source/01/used-d/tool", "complete")
	setIncrementalSeedAge(t, dir, "source/01/used-d/tool", cutoff-1)
	setIncrementalSeedAge(t, dir, "source/01/used-d", cutoff+1)
	for round := range 2 {
		want := "files copied: 2, files skipped: 6, MiB: 0.000"
		if round > 0 {
			want = "files copied: 0, files skipped: 8, MiB: 0.000"
		}
		if output := runIncrementalSeed(t, dir); !strings.Contains(output, want) {
			t.Fatal("expired entries were transferred", output)
		}
		for _, path := range []string{"old-a", "only-old-d", "00/old-d"} {
			if _, err := os.Stat(filepath.Join(dir, "destination", path)); !os.IsNotExist(err) {
				t.Fatal("expired entry survived or was resurrected", path, err)
			}
		}
		for _, path := range []string{"boundary-a", "only-boundary-a", "recent-a", "00/used-d/tool", "01/used-d/tool"} {
			if _, err := os.Stat(filepath.Join(dir, "destination", path)); err != nil {
				t.Fatal("recent entry was expired", path, err)
			}
		}
	}
}

func TestOwnBuildCacheUsesNewestEntryAcrossIdleWeekend(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	if w.Spec.ActiveDeadlineSeconds == nil {
		t.Fatal("missing build deadline")
	}
	// A Go cache hit can be an hour older than the start of the build.
	window := *w.Spec.ActiveDeadlineSeconds + 60*60
	dir := cacheSeedFixture(t)
	const latest = 1_700_000_000
	writeIncrementalSeed(t, dir, "seed/build/00/old-a", strings.Repeat("x", 1<<20))
	writeIncrementalSeed(t, dir, "seed/build/00/boundary-a", "keep")
	writeIncrementalSeed(t, dir, "seed/build/00/recent-d/tool", "executable")
	writeIncrementalSeed(t, dir, "seed/build/00/stale-d/tool", "stale")
	setIncrementalSeedAge(t, dir, "seed/build/existing", latest-1)
	setIncrementalSeedAge(t, dir, "seed/build/00/old-a", latest-window-1)
	setIncrementalSeedAge(t, dir, "seed/build/00/boundary-a", latest-window)
	setIncrementalSeedAge(t, dir, "seed/build/00/recent-d/tool", latest-4*3600)
	setIncrementalSeedAge(t, dir, "seed/build/00/recent-d", latest)
	setIncrementalSeedAge(t, dir, "seed/build/00/stale-d/tool", latest)
	setIncrementalSeedAge(t, dir, "seed/build/00/stale-d", latest-4*3600)
	// Go housekeeping must not make an older set of artifacts look cold.
	writeIncrementalSeed(t, dir, "seed/build/trim.txt", "trim marker")
	setIncrementalSeedAge(t, dir, "seed/build/trim.txt", latest+72*3600)

	log := runCacheSeedCommand(t, w, "cache-warm", dir)
	assertBuildSeedLog(t, log, "1.000")
	assertBuildSeedEntries(t, filepath.Join(dir, "cache/build"), true, "00/boundary-a", "00/recent-d/tool")
	assertBuildSeedEntries(t, filepath.Join(dir, "cache/build"), false, "00/old-a", "00/stale-d")
	assertBuildSeedEntries(t, filepath.Join(dir, "seed/build"), true, "00/old-a", "00/stale-d/tool")
}

func TestOwnBuildCacheSavePrunesAroundNewerSeedUse(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	dir := cacheSeedFixture(t)
	runCacheSeedCommand(t, w, "cache-warm", dir)
	const latest = 1_700_000_000
	writeIncrementalSeed(t, dir, "cache/build/00/old-a", strings.Repeat("x", 2<<20))
	writeIncrementalSeed(t, dir, "cache/build/00/shared-a", "keep")
	writeIncrementalSeed(t, dir, "seed/build/00/shared-a", "keep")
	writeIncrementalSeed(t, dir, "seed/build/00/expired-a", "prune")
	setIncrementalSeedAge(t, dir, "cache/build/00/old-a", latest-3*3600-1)
	setIncrementalSeedAge(t, dir, "cache/build/00/shared-a", latest-3600)
	setIncrementalSeedAge(t, dir, "cache/build/existing", latest-4*3600)
	setIncrementalSeedAge(t, dir, "seed/build/existing", latest-4*3600)
	setIncrementalSeedAge(t, dir, "seed/build/00/expired-a", latest-4*3600)
	setIncrementalSeedAge(t, dir, "seed/build/00/shared-a", latest)

	log := runCacheSeedCommand(t, w, "cache-save", dir)
	assertBuildSeedLog(t, log, "2.000")
	assertBuildSeedEntries(t, filepath.Join(dir, "seed/build"), true, "00/shared-a")
	assertBuildSeedEntries(t, filepath.Join(dir, "seed/build"), false, "00/old-a", "00/expired-a")
}

func TestOwnBuildCacheIgnoresEntryTimesAheadOfTheClock(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	dir := cacheSeedFixture(t)
	const latest = 1_700_000_000
	setIncrementalSeedAge(t, dir, "seed/build/existing", latest)
	writeIncrementalSeed(t, dir, "seed/build/00/used-a", "keep")
	setIncrementalSeedAge(t, dir, "seed/build/00/used-a", latest-3600)
	writeIncrementalSeed(t, dir, "seed/build/00/ahead-a", "clock skew")
	setIncrementalSeedAge(t, dir, "seed/build/00/ahead-a", 4_000_000_000) // Year 2096.

	runCacheSeedCommand(t, w, "cache-warm", dir)
	assertBuildSeedEntries(t, filepath.Join(dir, "cache/build"), true, "existing", "00/used-a")
	runCacheSeedCommand(t, w, "cache-save", dir)
	assertBuildSeedEntries(t, filepath.Join(dir, "seed/build"), true, "existing", "00/used-a")
}

func assertBuildSeedLog(t *testing.T, log, omittedMiB string) {
	t.Helper()
	pattern := `(?m)^files copied: \d+, files skipped: \d+, MiB: \d+\.\d{3}, seconds: \d+\.\d{3}, MiB left out: ` + regexp.QuoteMeta(omittedMiB) + `$`
	if len(regexp.MustCompile(pattern).FindAllString(log, -1)) != 1 {
		t.Fatal("expected one build-cache transfer line with omitted MiB", log)
	}
}

func assertBuildSeedEntries(t *testing.T, root string, present bool, names ...string) {
	t.Helper()
	for _, name := range names {
		_, err := os.Stat(filepath.Join(root, name))
		if (!present && os.IsNotExist(err)) || (present && err == nil) {
			continue
		}
		t.Errorf("%s/%s: expected presence %t, stat returned %v", root, name, present, err)
	}
}

func TestBuildCacheWarmsOnceAndLintUsesRunGoCache(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	assertBuildWarmsOnce(t, w)
	lint, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName("lint-and-guards-pass"))
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range lint.Container.VolumeMounts {
		if mount.MountPath == "/cache" && mount.Name == "cache" && mount.SubPath == "" && !mount.ReadOnly {
			return
		}
	}
	t.Fatal("lint must use the run's public Go cache", lint.Container.VolumeMounts)
}

func assertBuildWarmsOnce(t *testing.T, w *wf.Workflow) {
	t.Helper()
	warm := w.GetTemplateByName("cache-warm").Container
	if warm.Resources.Requests.Cpu().String() != "500m" || warm.Resources.Limits.Cpu().String() != "2" {
		t.Fatal("cache warm CPU request or limit changed", warm.Resources)
	}
	if !slices.Equal(warm.Command, []string{"bash", "hack/cache-warm.sh"}) || len(warm.Args) != 0 {
		t.Fatal("wrong build cache command", warm.Command, warm.Args)
	}
	body, err := os.ReadFile("../../hack/cache-warm.sh")
	if err != nil || strings.Count(string(body), `hack/cache-seed.py --build "$seed/build" "$cache/build"`) != 1 {
		t.Fatal("warm must copy the public build cache once", err)
	}
}

func incrementalSeedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"source", "destination"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeIncrementalSeed(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := testwait.WriteExecutable(path, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	setIncrementalSeedAge(t, dir, name, 1_699_900_000)
}

func setIncrementalSeedAge(t *testing.T, dir, name string, epoch int64) {
	t.Helper()
	stamp := time.Unix(epoch, 0)
	if err := os.Chtimes(filepath.Join(dir, name), stamp, stamp); err != nil {
		t.Fatal(err)
	}
}

func runIncrementalSeed(t *testing.T, dir string) string {
	t.Helper()
	code := `import runpy, sys, time
time.time = lambda: 1700000000
sys.argv = sys.argv[1:]
runpy.run_path(sys.argv[0], run_name='__main__')`
	command := exec.CommandContext(t.Context(), "python3", "-I", "-c", code, "../../hack/cache-seed.py", filepath.Join(dir, "source"), filepath.Join(dir, "destination"))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("cache copy: %v\n%s", err, output)
	}
	return string(output)
}
