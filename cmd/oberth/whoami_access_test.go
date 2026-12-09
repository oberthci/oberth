package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Instrument the actual client file-open boundary in a child test binary. This
// keeps the access spy out of production and catches even ignored read errors.
func TestWhoamiFileAccessBoundary(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "internal/client/profile.go")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	signature := "func openClientFile(root *os.Root, name string) (*os.File, error) {"
	if strings.Count(string(source), signature) != 1 {
		t.Fatal("file-access spy needs the client open boundary")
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
	temp := t.TempDir()
	instrumented := filepath.Join(temp, "profile.go")
	if err = os.WriteFile(instrumented, []byte(strings.Replace(string(source), signature, signature+spy, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	replace := inheritedWhoamiOverlay(t)
	replace[path] = instrumented
	overlay, _ := json.Marshal(map[string]any{"Replace": replace})
	overlayPath := filepath.Join(temp, "overlay.json")
	if err = os.WriteFile(overlayPath, overlay, 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "go", "test", "-overlay="+overlayPath, "-count=1", "./cmd/oberth", "-run", "^TestWhoamiFileAccessProbe$")
	command.Dir = root
	command.Env = append(os.Environ(), "OBERTH_WHOAMI_ACCESS_CHILD=1")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("file-access spy: %v\n%s", err, output)
	}
}

func TestWhoamiFileAccessProbe(t *testing.T) {
	if os.Getenv("OBERTH_WHOAMI_ACCESS_CHILD") != "1" {
		t.Skip("executed by the instrumented file-access test")
	}
	for _, mode := range whoamiModes() {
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

func inheritedWhoamiOverlay(t *testing.T) map[string]string {
	t.Helper()
	overlay := struct{ Replace map[string]string }{Replace: map[string]string{}}
	if path := os.Getenv("OBERTH_WHOAMI_SOURCE_OVERLAY"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &overlay); err != nil {
			t.Fatal(err)
		}
	}
	return overlay.Replace
}
