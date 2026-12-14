package service_test

import (
	"strings"
	"testing"
)

func TestCommitRefAbsenceRechecksAfterRepositoryRead(t *testing.T) {
	f := setup(t)
	before := f.store.native.Before
	reads := 0
	f.store.native.Before = func(name string, write bool) error {
		err := before(name, write)
		if name == "Repository" {
			reads++
			if reads == 3 {
				// Revoke while the final scoped repository read is in flight.
				f.store.mu.Lock()
				delete(f.store.Actors, caller().Fingerprint)
				f.store.mu.Unlock()
			}
		}
		return err
	}
	_, err := f.s.Status(t.Context(), caller(), viewQuery{Repo: repository, Ref: "main"})
	if reads != 3 || err == nil || strings.Contains(err.Error(), head) {
		t.Fatal("absence escaped the final delivery fence", reads, err)
	}
}
