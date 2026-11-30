//go:build linux

package gitcache

import (
	"os/exec"
	"strings"
	"testing"
)

func TestIdenticalHeadRejectsMalformedCommitBody(t *testing.T) {
	x := newAncestryIdentityFixture(t)
	cmd := exec.CommandContext(t.Context(), x.cache.config.Binary, "hash-object", "-w", "-t", "commit", "--literally", "--stdin")
	cmd.Dir = x.root
	cmd.Env = x.cache.commandEnv(nil)
	cmd.Stdin = strings.NewReader("invalid commit body\n")
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(data))
	}
	oid := strings.TrimSpace(string(data))
	if ok, err := x.cache.ancestor(t.Context(), x.root, oid, oid); err == nil || ok {
		t.Fatal("native ancestry accepted malformed commit", ok, err)
	}
	if ok, err := x.cache.reaches(t.Context(), x.root, oid, oid); err == nil || ok {
		t.Fatal("identical head accepted malformed commit body", ok, err)
	}
}
