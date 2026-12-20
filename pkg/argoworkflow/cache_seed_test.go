package argoworkflow

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/testwait"
	"github.com/oberthci/oberth/pkg/argoworkflow/defaults"
	core "k8s.io/api/core/v1"
)

func TestOwnCacheSeedsSeparateReadersAndWriters(t *testing.T) {
	for _, file := range []string{"build", "walk-vm"} {
		t.Run(file, func(t *testing.T) {
			w := cacheSeedWorkflow(t, file)
			assertSeedReaders(t, w)
			assertSeedOrdering(t, w, file)
			assertPublicSeedSource(t, w)
		})
	}
}

func TestOwnColdCacheLeavesSharedBuildSeedUntouched(t *testing.T) {
	w := cacheSeedWorkflow(t, "build")
	dir := cacheSeedFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "cold-cache"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(dir, "seed/build/existing")
	before, err := os.ReadFile(seed)
	if err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-warm", dir)
	if _, err := os.Stat(filepath.Join(dir, "cache/build/existing")); !os.IsNotExist(err) {
		t.Fatal("cold run imported the shared build cache", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cache/build/new"), []byte("cold compile"), 0644); err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-save", dir)
	after, err := os.ReadFile(seed)
	if err != nil || string(after) != string(before) {
		t.Fatal("cold run changed the shared build cache", string(after), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "seed/build/new")); !os.IsNotExist(err) {
		t.Fatal("cold run published build cache entries", err)
	}
	assertSeedDownloads(t, "build", dir)
}

func TestOwnCacheSaveMemoryHeadroom(t *testing.T) {
	for _, file := range []string{"build", "walk-vm"} {
		t.Run(file, func(t *testing.T) {
			resources := cacheSeedWorkflow(t, file).GetTemplateByName("cache-save").Container.Resources
			if resources.Requests.Memory().String() != "128Mi" || resources.Limits.Memory().String() != "512Mi" {
				t.Fatal("cache copy needs writeback headroom with a small scheduling request", resources)
			}
		})
	}
}

func TestCacheSeedConcurrentDestinationsKeepStaging(t *testing.T) {
	dir := t.TempDir()
	for _, leaf := range []string{"source", "destination", "other", "unrelated"} {
		if err := os.MkdirAll(filepath.Join(dir, leaf), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, leaf := range []string{"source/entry", "unrelated/keep"} {
		if err := os.WriteFile(filepath.Join(dir, leaf), []byte("complete"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "unrelated"), filepath.Join(dir, ".cache-seed-link")); err != nil {
		t.Fatal(err)
	}
	code := `import runpy, shutil, subprocess, sys
from pathlib import Path
original = shutil.copy2
def overlap(source, target, **kwargs):
    # The first copy holds its locks and owns target's staging directory.
    Path(target).write_text('first copy in progress')
    subprocess.run([sys.executable, '-I', sys.argv[0], sys.argv[1],
                    str(Path(sys.argv[2]).with_name('other')), '--build'], check=True, timeout=10)
    if Path(target).read_text() != 'first copy in progress':
        raise AssertionError('overlapping copy changed the first staging file')
    return original(source, target, **kwargs)
shutil.copy2 = overlap
sys.argv = sys.argv[1:]
runpy.run_path(sys.argv[0], run_name='__main__')
`
	command := exec.CommandContext(t.Context(), "python3", "-I", "-c", code, "../../hack/cache-seed.py", filepath.Join(dir, "source"), filepath.Join(dir, "destination"), "--build")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	for _, leaf := range []string{"destination/entry", "other/entry", "unrelated/keep", ".cache-seed-link/keep"} {
		if body, err := os.ReadFile(filepath.Join(dir, leaf)); err != nil || string(body) != "complete" {
			t.Fatal("overlapping copies damaged the cache or unrelated data", leaf, string(body), err)
		}
	}
}

func assertSeedReaders(t *testing.T, w *wf.Workflow) {
	t.Helper()
	for _, template := range w.Spec.Templates {
		if template.Container == nil {
			continue
		}
		effective, err := defaults.Template(w.Spec.TemplateDefaults, &template)
		if err != nil {
			t.Fatal(err)
		}
		wantReadonly := template.Name != "cache-warm" && template.Name != "cache-save"
		mount := cacheSeedMount(t, effective.Container, "seed")
		path, subpath := "/cache-seed", ""
		if slices.Contains([]string{"go", "go-shard", "browser", "go-prepare", "browser-prepare", "store-check", "lint-and-guards-pass", "policy-names-pass", "prepare-base", "release-bytes-build"}, template.Name) {
			path, subpath = "/cache/modules", "modules"
		}
		if mount.MountPath != path || mount.SubPath != subpath || mount.ReadOnly != wantReadonly {
			t.Fatal("shared seed writers must finish outside holds", template.Name, mount)
		}
		if wantReadonly {
			assertSeedModuleDirectory(t, effective.Container)
		}
	}
}

func assertSeedOrdering(t *testing.T, w *wf.Workflow, file string) {
	t.Helper()
	tasks := w.GetTemplateByName(w.Spec.Entrypoint).DAG.Tasks
	for _, task := range tasks {
		if task.Name == "prepare-base" && task.Depends != "cache-warm.Succeeded" {
			t.Fatal("Go writers must wait for module and build seeds", task)
		}
		if task.Name == "cache-save" {
			want := "release-bytes-build.Succeeded"
			if file == "build" {
				want += " && go-tests-pass-with-race.Succeeded && store-check.Succeeded && lint-and-guards-pass.Succeeded && policy-names-pass.Succeeded"
			}
			if task.Depends != want {
				t.Fatal("save must wait for all public cache writers", task)
			}
		}
	}
}

func assertPublicSeedSource(t *testing.T, w *wf.Workflow) {
	t.Helper()
	save, err := defaults.Template(w.Spec.TemplateDefaults, w.GetTemplateByName("cache-save"))
	if err != nil {
		t.Fatal(err)
	}
	if !cacheSeedMount(t, save.Container, "cache").ReadOnly {
		t.Fatal("save must only read the run cache")
	}
	for _, mount := range save.Container.VolumeMounts {
		if mount.Name == "lint-cache" {
			t.Fatal("secret-bearing cache must never be published")
		}
	}
}

func TestOwnCacheSeedCommands(t *testing.T) {
	for _, file := range []string{"build", "walk-vm"} {
		t.Run(file, func(t *testing.T) {
			w := cacheSeedWorkflow(t, file)
			dir := cacheSeedFixture(t)
			assertSeedRoundTrip(t, w, dir)
			assertPrivateLintSeed(t, file, dir)
			assertSeedDownloads(t, file, dir)
		})
	}
}

func TestCacheSeedPreservesToolExecutability(t *testing.T) {
	w := cacheSeedWorkflow(t, "walk-vm")
	dir := cacheSeedFixture(t)
	cache := filepath.Join(dir, "cache/build")
	tool := filepath.Join(cache, "00", "tool-d", "crane")
	if err := os.MkdirAll(filepath.Dir(tool), 0755); err != nil {
		t.Fatal(err)
	}
	// Build the pinned tool using the ordinary Go cache. Only its executable
	// enters this fixture, and direct execution proves warm did not need Go.
	command := exec.CommandContext(t.Context(), "go", "build", "-modfile=hack/tools/crane.mod", "-o", tool, "tool")
	command.Dir = "../.."
	command.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build pinned tool: %v\n%s", err, output)
	}
	runTool := func() []byte {
		output, err := exec.CommandContext(t.Context(), tool, "version").CombinedOutput()
		if err != nil {
			t.Fatalf("cached tool: %v\n%s", err, output)
		}
		return output
	}
	before := runTool()
	runCacheSeedCommand(t, w, "cache-save", dir)
	if err := os.Rename(cache, filepath.Join(dir, "previous-build")); err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-warm", dir)
	if after := runTool(); string(after) != string(before) {
		t.Fatalf("restored tool changed: before %q, after %q", before, after)
	}
}

func TestCacheSeedPreservesEntryAge(t *testing.T) {
	for _, file := range []string{"build", "walk-vm"} {
		t.Run(file, func(t *testing.T) {
			w := cacheSeedWorkflow(t, file)
			dir := cacheSeedFixture(t)
			old, leaves := cacheSeedAgedEntries(t, dir)
			for range 2 {
				runCacheSeedCommand(t, w, "cache-warm", dir)
				roots := []string{"cache/build"}
				runCacheSeedCommand(t, w, "cache-save", dir)
				roots = append(roots, "seed/build")
				for _, root := range roots {
					assertCacheSeedEntryAge(t, filepath.Join(dir, root), leaves, old)
				}
			}
		})
	}
}

func cacheSeedAgedEntries(t *testing.T, dir string) (time.Time, []string) {
	t.Helper()
	info, err := os.Stat(filepath.Join(dir, "seed/build/existing"))
	if err != nil {
		t.Fatal(err)
	}
	old := info.ModTime().Add(-time.Hour)
	// Go expires executable entries by directory mtime, other entries by file mtime.
	for _, leaf := range []string{"00/unused-a", "00/tool-d/tool"} {
		path := filepath.Join(dir, "seed/build", leaf)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := testwait.WriteExecutable(path, []byte("unused entry"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	leaves := []string{"00/unused-a", "00/tool-d/tool", "00/tool-d"}
	for _, leaf := range leaves {
		if err := os.Chtimes(filepath.Join(dir, "seed/build", leaf), old, old); err != nil {
			t.Fatal(err)
		}
	}
	return old, leaves
}

func assertCacheSeedEntryAge(t *testing.T, root string, leaves []string, old time.Time) {
	t.Helper()
	for _, leaf := range leaves {
		info, err := os.Stat(filepath.Join(root, leaf))
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(old) {
			t.Errorf("%s/%s: unused entry age reset to %s", root, leaf, info.ModTime())
		}
	}
}

func TestCacheSeedDoesNotResurrectEvictedEntries(t *testing.T) {
	for _, file := range []string{"build", "walk-vm"} {
		t.Run(file, func(t *testing.T) {
			w := cacheSeedWorkflow(t, file)
			dir := cacheSeedFixture(t)
			old, leaves := cacheSeedAgedEntries(t, dir)
			runCacheSeedCommand(t, w, "cache-warm", dir)
			// The seed entry becomes unused for over 48 hours before Go trims the run.
			expired := old.Add(-48 * time.Hour)
			for _, leaf := range leaves {
				if err := os.Chtimes(filepath.Join(dir, "seed/build", leaf), expired, expired); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				// Model Go trimming an unused entry from the run's native cache.
				for _, leaf := range leaves {
					if err := os.RemoveAll(filepath.Join(dir, "cache/build", leaf)); err != nil {
						t.Fatal(err)
					}
				}
				runCacheSeedCommand(t, w, "cache-save", dir)
				runCacheSeedCommand(t, w, "cache-warm", dir)
				assertEvictedSeedEntries(t, dir, leaves)
			}
		})
	}
}

func assertEvictedSeedEntries(t *testing.T, dir string, leaves []string) {
	t.Helper()
	for _, root := range []string{"seed/build", "cache/build"} {
		for _, leaf := range leaves {
			if _, err := os.Stat(filepath.Join(dir, root, leaf)); !os.IsNotExist(err) {
				t.Errorf("%s/%s resurrected evicted entry: %v", root, leaf, err)
			}
		}
	}
}

func cacheSeedFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, leaf := range []string{"cache/build", "seed/build", "lint", "bin", "native"} {
		if err := os.MkdirAll(filepath.Join(dir, leaf), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := testwait.WriteExecutable(filepath.Join(dir, "bin/go"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$DOWNLOAD_LOG\"\nif [ \"$*\" = 'list -m -json github.com/argoproj/argo-workflows/v4' ]; then printf '{\"Dir\":\"%s\"}\\n' \"$NATIVE_MODULE\"; fi\n"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "seed/build/existing"), []byte("existing warm cache"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		if err := os.WriteFile(filepath.Join(dir, "native", name), []byte("pinned native module"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func assertSeedRoundTrip(t *testing.T, w *wf.Workflow, dir string) {
	t.Helper()
	runCacheSeedCommand(t, w, "cache-warm", dir)
	existing, err := os.ReadFile(filepath.Join(dir, "cache/build/existing"))
	if err != nil || string(existing) != "existing warm cache" {
		t.Fatal("first run discarded the existing warm cache", err)
	}
	public := filepath.Join(dir, "cache/build/public")
	if err := os.WriteFile(public, []byte("compiled public source"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lint/private"), []byte("private lint cache"), 0644); err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-save", dir)
	if err := os.Remove(public); err != nil {
		t.Fatal(err)
	}
	runCacheSeedCommand(t, w, "cache-warm", dir)
	body, err := os.ReadFile(public)
	if err != nil || string(body) != "compiled public source" {
		t.Fatal("run did not recover public build seed", string(body), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache/private")); !os.IsNotExist(err) {
		t.Fatal("private lint state entered public cache", err)
	}
}

func assertPrivateLintSeed(t *testing.T, file, dir string) {
	t.Helper()
	if file == "build" {
		if _, err := os.Stat(filepath.Join(dir, "lint/build")); !os.IsNotExist(err) {
			t.Fatal("warm created a second Go cache for lint", err)
		}
		if body, err := os.ReadFile(filepath.Join(dir, "lint/private")); err != nil || string(body) != "private lint cache" {
			t.Fatal("private lint analysis cache changed", err)
		}
	}
}

func assertSeedDownloads(t *testing.T, file, dir string) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(dir, "downloads"))
	if err != nil || !strings.Contains(string(log), "mod download") || strings.Contains(string(log), "-mod=mod") {
		t.Fatal("module preparation missing or changes readonly policy", string(log), err)
	}
	if file == "build" && (!strings.Contains(string(log), "list -m -json github.com/argoproj/argo-workflows/v4") || !strings.Contains(string(log), "/argo.mod") || !strings.Contains(string(log), "-C test/walk/fixture mod download")) {
		t.Fatal("native controller and nested module closures must be prepared", string(log))
	}
}

func cacheSeedWorkflow(t *testing.T, name string) *wf.Workflow {
	t.Helper()
	body, err := os.ReadFile("../../.oberth/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := Decode(body)
	if err != nil {
		t.Fatal(err)
	}
	if w.GetTemplateByName("cache-warm") == nil || w.GetTemplateByName("cache-save") == nil {
		t.Fatal("public cache needs an unarmed warm/save lifecycle")
	}
	return w
}

func cacheSeedMount(t *testing.T, container *core.Container, name string) core.VolumeMount {
	t.Helper()
	for _, mount := range container.VolumeMounts {
		if mount.Name == name {
			return mount
		}
	}
	t.Fatal("missing cache mount", name)
	return core.VolumeMount{}
}

func assertSeedModuleDirectory(t *testing.T, container *core.Container) {
	t.Helper()
	env := map[string]string{}
	for _, variable := range container.Env {
		env[variable.Name] = variable.Value
	}
	if env["GOMODCACHE"] != "/cache/modules" || !strings.Contains(env["GOFLAGS"], "-mod=readonly") || strings.Contains(env["GOFLAGS"], "-mod=mod") {
		t.Fatal("Go must read the prepared module seed without changing module policy", env["GOMODCACHE"], env["GOFLAGS"])
	}
}

func runCacheSeedCommand(t *testing.T, w *wf.Workflow, name, dir string) string {
	t.Helper()
	step := w.GetTemplateByName(name)
	if step == nil {
		t.Fatal("missing seed lifecycle", name)
	}
	replace := strings.NewReplacer("/cache-seed/", filepath.Join(dir, "seed")+"/", "/lint-cache/", filepath.Join(dir, "lint")+"/", "/cache/", filepath.Join(dir, "cache")+"/", "{{workflow.name}}", "test-run", ".oberth/cold-cache", filepath.Join(dir, "cold-cache"))
	args := append([]string{}, step.Container.Command[1:]...)
	for _, arg := range step.Container.Args {
		args = append(args, replace.Replace(arg))
	}
	command := exec.CommandContext(t.Context(), step.Container.Command[0], args...)
	command.Dir = "../.."
	command.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "DOWNLOAD_LOG="+filepath.Join(dir, "downloads"), "NATIVE_MODULE="+filepath.Join(dir, "native"))
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, output)
	}
	return string(output)
}

func TestCacheSeedKeepsCompleteEntriesOnCopyFailure(t *testing.T) {
	dir := t.TempDir()
	for _, leaf := range []string{"source", "destination"} {
		if err := os.Mkdir(filepath.Join(dir, leaf), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, leaf, "entry"), []byte("complete"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "source/entry"), []byte("new complete entry"), 0644); err != nil {
		t.Fatal(err)
	}
	code := `import runpy, shutil, subprocess, sys
from pathlib import Path
probe = '''import fcntl, os, sys
for path in sys.argv[1:]:
    descriptor = os.open(path, os.O_RDONLY)
    try:
        fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        pass
    else:
        raise AssertionError('cache copy is not locked: ' + path)
'''
def partial(source, target, **kwargs):
    subprocess.run([sys.executable, '-I', '-c', probe, *sys.argv[1:3]], check=True)
    Path(target).write_text('partial')
    raise OSError('copy failed')
shutil.copyfile = partial
sys.argv = sys.argv[1:]
try:
    runpy.run_path(sys.argv[0], run_name='__main__')
except OSError:
    pass
else:
    raise AssertionError('copy failure was not exercised')
`
	command := exec.CommandContext(t.Context(), "python3", "-I", "-c", code, "../../hack/cache-seed.py", filepath.Join(dir, "source"), filepath.Join(dir, "destination"), "--build")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatal(err, string(output))
	}
	body, err := os.ReadFile(filepath.Join(dir, "destination/entry"))
	if err != nil || string(body) != "complete" {
		t.Fatal("failed copy replaced a complete seed entry", string(body), err)
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".cache-seed-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatal("failed copy left temporary state", leftovers, err)
	}
}
