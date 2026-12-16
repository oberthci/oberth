//go:build linux

package store

import (
	"errors"
	"runtime"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestGroupCommitGrantValidatorStaysWithCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, p := groupFixture(t)
		repo := atomicRepository(t, s)
		p.commits.Store(0)
		snapshots := make([]stateport.AuthoritySnapshot, 2)
		var validated [2]bool
		call := func(i int, path string) func() error {
			return func() error {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				thread := syscall.Gettid()
				value, err := s.ChangeGrant(t.Context(), stateport.Action{Actor: "operator"}, stateport.GrantChange{Kind: stateport.GrantStorePath, Repository: repo.Canonical, File: "build.yaml", Step: "build", Path: path}, func(stateport.AuthoritySnapshot) error {
					validated[i] = true
					if syscall.Gettid() != thread {
						return errors.New("validator moved off its caller's locked thread")
					}
					return nil
				})
				snapshots[i] = value
				return err
			}
		}
		for _, err := range finishGroup(t, startGroup(t, p, call(0, "registry/first"), call(1, "registry/last")), 2) {
			requireOK(t, err)
		}
		if !validated[0] || !validated[1] || len(snapshots[0].Grants) != 1 || len(snapshots[1].Grants) != 2 || p.commits.Load() != 1 {
			t.Fatal("validator/output ordering changed", snapshots, p.commits.Load())
		}
	})
}
