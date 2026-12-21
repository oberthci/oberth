package assistpatch

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"testing"
)

func TestOberthRefusalNamesFirstPath(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".oberth/z.txt", []byte("z"))
	put(t, root, ".oberth/a.txt", []byte("a"))
	_, err := CollectSource(t.Context(), root, Snapshot{}, SourcePolicy{})
	requireOberthPath(t, err, ".oberth/a.txt")
	patch := strings.ReplaceAll(strings.ReplaceAll(sourceFix, "a/a", "a/.oberth/build.yaml"), "b/a", "b/.oberth/build.yaml")
	_, err = ParseSubmission(t.Context(), patch)
	requireOberthPath(t, err, ".oberth/build.yaml")
}

func TestReviewedCommitRefusesOberthFiles(t *testing.T) {
	for _, path := range []string{".oberth/build.yaml", ".oberth/promotions.yaml", ".oberth/issues.yaml", ".oberth/schedules.yaml", ".oberth/notes.txt"} {
		t.Run(path, func(t *testing.T) {
			_, err := Empty().Replace(1, Base{Files: map[string]File{}}, CommitFiles{Commit: strings.Repeat("a", 40), Paths: map[string]bool{path: true}, Files: map[string]File{path: {Data: []byte("fix")}}})
			requireOberthPath(t, err, path)
		})
	}
}

func requireOberthPath(t *testing.T, err error, path string) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != "patch includes .oberth files" || !strings.Contains(p.Detail, path) {
		t.Fatalf("missing refused path %s: %v / %+v", path, err, p)
	}
}
