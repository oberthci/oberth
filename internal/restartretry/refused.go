package restartretry

import (
	"errors"
	"syscall"
)

// RefusedDial recognizes only a refused initial dial, including wrapped errors.
// Every joined branch must be a refusal; permanent errors fail closed.
func RefusedDial(err error) bool {
	return transient(err, false, refusedLeaf)
}

func refusedLeaf(err error, dial bool) bool {
	return dial && errors.Is(err, syscall.ECONNREFUSED)
}
