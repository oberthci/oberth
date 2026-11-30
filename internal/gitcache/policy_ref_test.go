package gitcache

import (
	"strings"
	"testing"
)

func TestDefaultProofRequiresExactCanonicalRefNames(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, name := range []string{"refs/heads/main", "main", "refs/heads/trunk", "refs/tags/main"} {
		t.Run(name, func(t *testing.T) {
			head, err := parseRemoteRef([]byte(sha+"\t"+name+"\n"), "refs/heads/main")
			if name == "refs/heads/main" {
				if err != nil || head.Name != name || head.CommitSHA != sha || head.ObjectSHA != sha {
					t.Fatal("canonical head did not identify its commit", head, err)
				}
			} else if !isAbsent(err) {
				t.Fatal("forge answered for a different or abbreviated name", head, err)
			}
		})
	}
}
