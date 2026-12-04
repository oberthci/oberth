package argojob

import (
	"context"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

func bindHoldSocket(_ context.Context, name string) (net.Listener, error) {
	listener, err := net.Listen("unix", name)
	if err != nil {
		return nil, fmt.Errorf("hold socket name taken")
	}
	// Same-user authored code must not duplicate or control the owner's socket.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("hold owner protection unavailable")
	}
	return listener, nil
}
