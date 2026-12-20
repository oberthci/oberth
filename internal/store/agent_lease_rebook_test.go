package store

import (
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestAgentLeaseRebookingAtCapacity(t *testing.T) {
	s := testStore(t)
	now := testOptions().Clock()
	root := stateport.AgentLease{
		ID: "root-1", TokenDigest: "root-digest-1", Label: model.IssueSession{Owner: "worker", Agent: "root"},
		Action: model.AgentAction{At: now},
	}
	child := root
	child.ID, child.Bridge, child.TokenDigest, child.Label.Agent = "child-1", "root-key", "child-digest", "child"
	book := func(key string, lease stateport.AgentLease, parent string, want bool) {
		t.Helper()
		ok, err := s.BookAgentLease(t.Context(), key, lease, parent)
		if err != nil || ok != want {
			t.Fatalf("booking accepted = %v, want %v (%v)", ok, want, err)
		}
	}
	book("root-key", root, "", true)
	book("child-key", child, root.TokenDigest, true)
	for n := range stateport.AgentLeaseUplinkLimit - 2 {
		key := fmt.Sprintf("fixture-%d", n)
		v := root
		v.ID, v.TokenDigest = key, key
		book(key, v, "", true)
	}
	next := root
	next.ID, next.TokenDigest = "root-2", "root-digest-2"
	book("extra-key", next, "", false)
	book("root-key", next, "", true)
	for _, digest := range []string{root.TokenDigest, child.TokenDigest} {
		if _, err := s.AgentLeaseByToken(t.Context(), digest, now); err == nil {
			t.Fatal("root replacement left a previous token live")
		}
	}
	book("child-key", child, root.TokenDigest, false)
	book("child-key", child, next.TokenDigest, true)
}
