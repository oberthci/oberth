package stepmodel

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestTaskWaitKeepsToolAndUntil(t *testing.T) {
	for _, c := range []struct {
		tool, until string
		want        *NextStep
	}{
		{"run_wait", "held", NextCall("run_wait", map[string]any{"id": "r", "until": "held", "after_task": "T"})},
		{"run_wait", "finished", NextCall("run_wait", map[string]any{"id": "r", "until": "finished"})},
		{"run_wait", "", NextCall("run_wait", map[string]any{"id": "r"})},
		{"commit_wait", "", NextCall("commit_wait", map[string]any{"id": "r"})},
	} {
		if got := TaskWait(c.tool, "r", c.until, "T"); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q: %#v", c.tool, c.until, got)
		}
	}
	if got := TaskWait("run_wait", "r", "held", "T").CallText(); got != `run_wait {"after_task":"T","id":"r","until":"held"}` {
		t.Fatal(got)
	}
}

// Server results, cursor refusals and bridge displays share TaskWait; no
// production file builds an after_task call of its own.
func TestHeldTaskContinuationHasOneBuilder(t *testing.T) {
	build := regexp.MustCompile(`"after_task"\s*:|\["after_task"\]\s*=[^=]|AfterTask:\s`)
	var copies []string
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !productionSource(path, d) {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil && build.Match(data) {
			copies = append(copies, path)
		}
		return err
	})
	if err != nil || len(copies) != 0 {
		t.Fatal("held Task continuation built outside stepmodel.TaskWait", copies, err)
	}
}

// productionSource selects non-test Go files other than the builder itself.
func productionSource(path string, d fs.DirEntry) bool {
	return !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") &&
		!strings.Contains(filepath.ToSlash(path), "/testdata/") && filepath.ToSlash(path) != "../../internal/stepmodel/next.go"
}
