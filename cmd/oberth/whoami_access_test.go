package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/releaseverify/verifytest"
)

//nolint:gochecknoglobals // TestMain builds the probe once, before any test clock starts.
var whoamiProbe struct {
	path string
	err  error
}

// Instrument the actual client file-open boundary in a child test binary. This
// keeps the access spy out of production and catches even ignored read errors.
func TestWhoamiFileAccessBoundary(t *testing.T) {
	t.Parallel()
	if whoamiProbe.err != nil || whoamiProbe.path == "" {
		t.Fatal("file-access spy was not built before the tests:", whoamiProbe.err)
	}
	// The spy reads process environment, so a child runs its subtests in turn; one child per mode runs in parallel.
	modes := whoamiModes()
	outputs, errs := make([][]byte, len(modes)), make([]error, len(modes))
	var children sync.WaitGroup
	for i := range modes {
		children.Go(func() {
			command := exec.CommandContext(t.Context(), whoamiProbe.path, "-test.run=^TestWhoamiFileAccessProbe$", "-test.count=1", "-test.v", "-test.timeout=2m")
			command.Env = append(os.Environ(), "OBERTH_WHOAMI_ACCESS_CHILD="+strconv.Itoa(i))
			outputs[i], errs[i] = command.CombinedOutput()
		})
	}
	children.Wait()
	for i, output := range outputs {
		if errs[i] != nil || !strings.Contains(string(output), "--- PASS: TestWhoamiFileAccessProbe ") {
			t.Fatalf("file-access spy: %v\n%s", errs[i], output)
		}
	}
}

// whoamiProbeSelected reads the test flags; listings and runs without the
// boundary test skip the build. An unreadable pattern still builds.
func whoamiProbeSelected() bool {
	if !flag.Parsed() {
		flag.Parse()
	}
	if flag.Lookup("test.list").Value.String() != "" {
		return false
	}
	pattern, _, _ := strings.Cut(flag.Lookup("test.run").Value.String(), "/")
	matched, err := regexp.MatchString(pattern, "TestWhoamiFileAccessBoundary")
	return matched || err != nil
}

// buildWhoamiProbe compiles the instrumented child once, outside test timing.
func buildWhoamiProbe(directory string) {
	whoamiProbe.path, whoamiProbe.err = compileWhoamiProbe(filepath.Join(directory, "whoami-probe"))
}

func compileWhoamiProbe(directory string) (string, error) {
	root, err := filepath.Abs("../..")
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, "internal/client/profile.go")
	source, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	signature := "func openClientFile(root *os.Root, name string) (*os.File, error) {"
	if strings.Count(string(source), signature) != 1 {
		return "", errors.New("file-access spy needs the client open boundary")
	}
	spy := `
 if trace := os.Getenv("OBERTH_WHOAMI_TRACE"); trace != "" {
  file, err := os.OpenFile(trace, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
  if err != nil { panic("file-access spy trace failed") }
  _, err = file.WriteString(name+"\n")
  closeErr := file.Close()
  if err != nil || closeErr != nil { panic("file-access spy trace failed") }
  if name != "installation.json" { panic("whoami opened a file outside the fixed-name boundary") }
 }

 if change := os.Getenv("OBERTH_WHOAMI_CHANGE"); change != "" && name == "installation.json" {
  path := filepath.Join(root.Name(),name)
  var err error
  switch change {
  case "inode swap": err = os.Rename(path+".replacement",path)
  case "link swap": err = os.Link(path,path+".link")
  case "mode swap": err = os.Chmod(path,0644)
  case "symlink swap":
   err = os.Remove(path)
   if err == nil { err = os.Symlink(path+".replacement",path) }
  }
  if err != nil { panic("file-access spy swap failed") }
 }
 `
	if err = os.Mkdir(directory, 0700); err != nil {
		return "", err
	}
	instrumented := filepath.Join(directory, "profile.go")
	if err = os.WriteFile(instrumented, []byte(strings.Replace(string(source), signature, signature+spy, 1)), 0600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return verifytest.BuildReplacing(ctx, directory, map[string]string{path: instrumented})
}

func TestWhoamiFileAccessProbe(t *testing.T) {
	child := os.Getenv("OBERTH_WHOAMI_ACCESS_CHILD")
	if child == "" {
		t.Skip("executed by the instrumented file-access test")
	}
	modes := whoamiModes()
	index, err := strconv.Atoi(child)
	if err != nil || index < 0 || index >= len(modes) {
		t.Fatal("file-access probe needs a whoami mode index")
	}
	for _, mode := range modes[index : index+1] {
		for _, kind := range []string{"distinct", "self", "case alias", "private symlink", "metadata symlink", "metadata hardlink", "key content", "public permissions", "inode swap", "link swap", "mode swap", "symlink swap"} {
			t.Run(kind+strings.Join(mode, " "), func(t *testing.T) { checkWhoamiAccessProbe(t, mode, kind) })
		}
	}
}

func checkWhoamiAccessProbe(t *testing.T, mode []string, kind string) {
	t.Helper()
	a, _, _, private := whoamiFixture(t)
	path := filepath.Join(a.base, "joined", "installation.json")
	prepareWhoamiAccessProbe(t, path, kind, private)
	if strings.HasSuffix(kind, " swap") {
		t.Setenv("OBERTH_WHOAMI_CHANGE", kind)
	}
	trace := filepath.Join(t.TempDir(), "opens")
	t.Setenv("OBERTH_WHOAMI_TRACE", trace)
	want := "installation.json\n"
	switch kind {
	case "metadata symlink", "metadata hardlink", "public permissions":
		want = ""
	}
	args := append([]string{"whoami"}, mode...)
	switch kind {
	case "metadata symlink", "metadata hardlink", "key content", "public permissions", "inode swap", "link swap", "mode swap", "symlink swap":
		checkWhoamiAliasRefusal(t, a, args, private)
	default:
		assertWhoamiNoSecrets(t, private, whoamiOutput(t, a, args))
	}
	got, err := os.ReadFile(trace)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatal("whoami violated the fixed-name file-access boundary")
	}
}

func prepareWhoamiAccessProbe(t *testing.T, path, kind string, private []byte) {
	t.Helper()
	key := whoamiProbeKey(t, path, kind, private)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	// None of these content-supplied paths authorizes any file access.
	for _, field := range []string{"admin_key", "admin_certificate", "ca_file", "known_hosts"} {
		record[field] = key
	}
	raw, err = json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	replaceWhoamiProbeMetadata(t, path, kind, private)
}

func whoamiProbeKey(t *testing.T, path, kind string, private []byte) string {
	t.Helper()
	dir := filepath.Dir(path)
	key := filepath.Join(dir, "private.crt")
	switch kind {
	case "self":
		key = path
	case "case alias":
		key = filepath.Join(dir, "INSTALLATION.JSON")
	case "private symlink":
		if err := os.Symlink(path, key); err != nil {
			t.Fatal(err)
		}
	default:
		if err := os.WriteFile(key, private, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return key
}

func replaceWhoamiProbeMetadata(t *testing.T, path, kind string, private []byte) {
	t.Helper()
	key := filepath.Join(filepath.Dir(path), "private.crt")
	var err error
	switch kind {
	case "metadata symlink", "metadata hardlink":
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if kind == "metadata symlink" {
			err = os.Symlink(key, path)
		} else {
			err = os.Link(key, path)
		}
	case "inode swap", "symlink swap":
		err = os.WriteFile(path+".replacement", []byte(`{"server_url":"https://swapped.invalid","identity":"replacement"}`), 0600)
	case "key content":
		err = os.WriteFile(path, private, 0600)
	case "public permissions":
		err = os.Chmod(path, 0644)
	}
	if err != nil {
		t.Fatal(err)
	}
}
