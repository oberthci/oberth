//go:build !linux

package argojob

import "testing"

func TestHoldAbstractSocketNameTaken(t *testing.T) {
	t.Skip("abstract Unix sockets require Linux")
}

func TestHoldOwnerNotDumpable(t *testing.T) {
	t.Skip("PR_SET_DUMPABLE requires Linux")
}

func TestHoldAbstractSocketRealOwner(t *testing.T) {
	t.Skip("abstract Unix sockets require Linux")
}

func TestHoldOwnerDeathRebindRefused(t *testing.T) {
	t.Skip("SO_PEERCRED and abstract Unix sockets require Linux")
}

func TestHoldOwnerIdentityPrecedesAuthoredOutput(t *testing.T) {
	t.Skip("hold process identity and abstract Unix sockets require Linux")
}
