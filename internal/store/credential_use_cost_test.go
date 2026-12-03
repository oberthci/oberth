package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAuthenticationAccountsOnlyDueUses(t *testing.T) {
	s := testStore(t)
	s.stopUses()
	<-s.usesDone
	c := atomicCredential(t, s)
	requireOK(t, s.AddCredential(t.Context(), stateport.Action{Actor: "operator"}, c))
	_, err := s.Authenticate(t.Context(), 0, c.Digest)
	requireOK(t, err)
	select {
	case digest := <-s.uses:
		requireOK(t, s.touchUses(t.Context(), []string{digest}))
	default:
		t.Fatal("first authentication lost use accounting")
	}
	for range 100 {
		_, err := s.Authenticate(t.Context(), 0, c.Digest)
		requireOK(t, err)
	}
	select {
	case <-s.uses:
		t.Fatal("fresh credential use requested another writer transaction")
	default:
	}
	clock := s.options.Clock
	s.options.Clock = func() time.Time { return clock().Add(time.Minute + time.Nanosecond) }
	_, err = s.Authenticate(t.Context(), 0, c.Digest)
	requireOK(t, err)
	select {
	case digest := <-s.uses:
		requireOK(t, s.touchUses(t.Context(), []string{digest}))
	default:
		t.Fatal("expired accounting interval lost its update")
	}
	var last string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT last_used FROM credentials WHERE digest=?`, c.Digest).Scan(&last))
	if last != s.options.Clock().UTC().Format(timestampFormat) {
		t.Fatal("due accounting did not persist the current use", last)
	}
}
