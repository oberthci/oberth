package gittest

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// Fixture contains a bare store and an independent author worktree.
type Fixture struct {
	Root, Work, Bare, Binary, Commit string
	// Registration supplies the repository ID and identity fingerprint for cache lookups.
	Registration func() (int64, string, error)
}

func New(t *testing.T) *Fixture { return NewFormat(t, "sha1") }

// NewFormat copies a pristine fixture for the selected Git and object format.
// OBERTH_TEST_GIT selects the executable, otherwise the first Git on PATH is used.
func NewFormat(t *testing.T, format string) *Fixture {
	t.Helper()
	binary := os.Getenv("OBERTH_TEST_GIT")
	var err error
	if binary == "" {
		binary, err = exec.LookPath("git")
	}
	if err != nil {
		t.Fatal(err)
	}
	initial := initialRepository(t, repositoryKind{binary: binary, format: format})
	f := repositoryPaths(t.TempDir(), binary)
	f.Commit = initial.commit
	if err := os.CopyFS(f.Root, initial.files); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Bare, "remote", "set-url", "origin", f.Work)
	return f
}

type repositoryKind struct {
	binary string
	format string
}

type repositoryImage struct {
	commit string
	files  fstest.MapFS
}

//nolint:gochecknoglobals // Files are published once and are read only thereafter.
var initialRepositories = struct {
	sync.Mutex
	images map[repositoryKind]repositoryImage
}{images: make(map[repositoryKind]repositoryImage)}

func initialRepository(t *testing.T, kind repositoryKind) repositoryImage {
	t.Helper()
	initialRepositories.Lock()
	defer initialRepositories.Unlock()
	if initial, ok := initialRepositories.images[kind]; ok {
		return initial
	}
	f := buildRepository(t, kind)
	initial := repositoryImage{commit: f.Commit, files: make(fstest.MapFS)}
	source := os.DirFS(f.Root)
	err := fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		file := &fstest.MapFile{Mode: info.Mode(), ModTime: info.ModTime()}
		switch {
		case info.IsDir():
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(source, path)
			if err != nil {
				return err
			}
			file.Data = []byte(target)
		default:
			file.Data, err = fs.ReadFile(source, path)
			if err != nil {
				return err
			}
		}
		initial.files[path] = file
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	initialRepositories.images[kind] = initial
	return initial
}

func repositoryPaths(root, binary string) *Fixture {
	return &Fixture{
		Root:   root,
		Work:   filepath.Join(root, "author"),
		Bare:   filepath.Join(root, "upstream.git"),
		Binary: binary,
	}
}

func buildRepository(t *testing.T, kind repositoryKind) *Fixture {
	t.Helper()
	f := repositoryPaths(t.TempDir(), kind.binary)
	if err := os.MkdirAll(f.Work, 0700); err != nil {
		t.Fatal(err)
	}
	f.Git(t, f.Work, "init", "--initial-branch=main", "--object-format="+kind.format)
	f.Git(t, f.Work, "config", "user.name", "Oberth")
	f.Git(t, f.Work, "config", "user.email", "ci@oberth.ci")
	f.Write(t, "file.txt", []byte("exact source\n"))
	f.Commit = f.CommitFile(t, "initial")
	f.Git(t, f.Work, "clone", "--bare", f.Work, f.Bare)
	return f
}

// FixedDate is the author and committer date of every fixture commit made
// without an explicit date, so fixture object IDs are the same on every run.
const FixedDate = "2000-01-01T00:00:00Z"

func (f *Fixture) Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return f.git(t, FixedDate, dir, args...)
}
func (f *Fixture) git(t *testing.T, date, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(f.Binary, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "gc.autoDetach=false", "-c", "maintenance.autoDetach=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=/usr/bin:/bin",
		"HOME=/nonexistent",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_DATE=" + date,
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func (f *Fixture) Write(t *testing.T, name string, body []byte) {
	t.Helper()
	p := filepath.Join(f.Work, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, body, 0600); err != nil {
		t.Fatal(err)
	}
}
func (f *Fixture) CommitFile(t *testing.T, message string) string {
	t.Helper()
	return f.CommitFileAt(t, message, FixedDate)
}

// CommitFileAt commits the work tree with date as its author and committer date.
func (f *Fixture) CommitFileAt(t *testing.T, message, date string) string {
	t.Helper()
	f.Git(t, f.Work, "add", ".")
	f.git(t, date, f.Work, "commit", "-m", message)
	return f.Git(t, f.Work, "rev-parse", "HEAD")
}
