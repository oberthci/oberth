package argojob

import (
	"context"
	"net"
	"sync/atomic"
	"time"
)

type holdServer struct {
	owner atomic.Pointer[holdOwner]
}

func (r holdRuntime) serve(ctx context.Context) {
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		// Fix the admission state at accept, so pre-hold requests cannot wait
		// for a later hold and acquire authority over it.
		if owner := r.server.owner.Load(); owner != nil {
			go owner.request(ctx, conn)
		} else {
			go r.unavailable(conn)
		}
	}
}

func (r holdRuntime) unavailable(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(r.now().Add(time.Second))
	var request holdRequest
	if readHoldFrame(conn, &request) == nil {
		_ = writeHoldFrame(conn, holdUnavailableFrame(request))
	}
}

func (r holdRuntime) socketName(uid string) string {
	if r.socket != "" {
		return r.socket
	}
	return "@oberth-hold-" + uid
}
