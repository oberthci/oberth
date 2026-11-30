package gitcache

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/sourcecontract"
)

func sourceTreeGit(t *testing.T, dir, input string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return out
}

func TestAssistSourceTreeIncludesOmittedTypes(t *testing.T) {
	dir := t.TempDir()
	sourceTreeGit(t, dir, "", "init", "--quiet")
	blob := strings.TrimSpace(string(sourceTreeGit(t, dir, "target", "hash-object", "-w", "--stdin")))
	records := fmt.Sprintf("100644 blob %s\tregular\n100755 blob %s\texecutable\n120000 blob %s\tlink\n160000 commit %s\tsubmodule\n", blob, blob, blob, strings.Repeat("1", 40))
	tree := strings.TrimSpace(string(sourceTreeGit(t, dir, records, "mktree")))
	data := sourceTreeGit(t, dir, "", "ls-tree", "-r", "-l", "-z", tree)
	modes, err := sourceTreeModes(data)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]int64{"regular": 0100644, "executable": 0100755, "link": 0120000, "submodule": 0160000} {
		if modes[p] != want {
			t.Fatalf("C type omitted: %s=%o, want %o", p, modes[p], want)
		}
	}
}

func TestAssistSourceTreeBound(t *testing.T) {
	var records strings.Builder
	for i := 0; i < sourcecontract.MaxTreeEntries; i++ {
		fmt.Fprintf(&records, "100644 blob %s 0\tf%d\x00", strings.Repeat("a", 40), i)
	}
	if _, err := sourceTreeModes([]byte(records.String())); err != nil {
		t.Fatal("bounded tree refused", err)
	}
	records.WriteString("100644 blob " + strings.Repeat("a", 40) + " 0\textra\x00")
	if _, err := sourceTreeModes([]byte(records.String())); err == nil {
		t.Fatal("C tree inventory unbounded")
	}
	if _, err := sourceTreeModes([]byte("100644 blob a 0\tunterminated")); err == nil {
		t.Fatal("truncated tree accepted")
	}
}
