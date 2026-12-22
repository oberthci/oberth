package sourceplugin

import (
	"io"
	"os"
	"time"
)

// sourceReadIdle bounds a silent connection independently of TCP keepalive.
// Each successful body read permits another 30 seconds; it is not a total
// transfer deadline. Recovery still shares Load's existing deadline.
const sourceReadIdle = 30 * time.Second

type idleSourceReader struct{ body io.ReadCloser }

func (r idleSourceReader) Read(p []byte) (int, error) {
	expired := make(chan struct{})
	timer := time.AfterFunc(sourceReadIdle, func() {
		// HTTP response bodies allow concurrent Close to unblock Read.
		_ = r.body.Close()
		close(expired)
	})
	n, err := r.body.Read(p)
	if !timer.Stop() {
		<-expired
		return n, os.ErrDeadlineExceeded
	}
	return n, err
}
