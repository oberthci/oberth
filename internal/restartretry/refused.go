package restartretry

import (
	"errors"
	"net"
	"syscall"
)

// RefusedDial recognizes only a refused initial dial, including wrapped errors.
// Every joined branch must be a refusal; permanent errors fail closed.
func RefusedDial(err error) bool {
	var operation *net.OpError
	return errors.As(err, &operation) && operation.Op == "dial" && transient(err, false, refusedLeaf)
}

func refusedLeaf(err error, _ bool) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
