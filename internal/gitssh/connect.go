package gitssh

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/oberthci/oberth/internal/restartretry"
)

const serverWait = 75 * time.Second
const serverWaitNotice = "Server is not answering; trying again for up to 75 s."

// connect retries only a refused initial TCP dial. Returning a socket ends
// this wait; neither SSH handshakes nor Git commands can enter it again.
func (c Config) connect(ctx context.Context, diagnostics io.Writer) (net.Conn, error) {
	dial := c.Dial
	if dial == nil {
		dial = func(ctx context.Context, address string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", address)
		}
	}
	if !c.WaitForServer {
		return dial(ctx, c.address())
	}
	waiting, cancel := context.WithTimeout(ctx, serverWait)
	defer cancel()
	conn, err := dial(waiting, c.address())
	if !restartretry.RefusedDial(err) {
		return conn, err
	}
	stopNotice := connectionNotice(diagnostics)
	defer stopNotice()
	for delay := 100 * time.Millisecond; ; delay = min(2*delay, 2*time.Second) {
		if err := restartretry.Wait(waiting, delay); err != nil {
			return nil, err
		}
		conn, err = dial(waiting, c.address())
		if !restartretry.RefusedDial(err) {
			return conn, err
		}
	}
}

// Join a fired notice before the caller starts writing its final diagnostic.
func connectionNotice(out io.Writer) func() {
	done := make(chan struct{})
	timer := time.AfterFunc(2*time.Second, func() {
		if out != nil {
			_, _ = fmt.Fprintln(out, serverWaitNotice)
		}
		close(done)
	})
	return func() {
		if !timer.Stop() {
			<-done
		}
	}
}
