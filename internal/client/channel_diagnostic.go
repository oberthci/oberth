package client

import (
	"bytes"
	"io"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

func bridgeDiagnostics(out io.Writer, channel bool) io.Writer {
	if channel {
		return channelDiagnostics(out)
	}
	if out != nil {
		return &diagnosticWriter{out: out}
	}
	return nil
}

// Channel diagnostics use only sinks that can accept an immediate write.
// Dropping a line leaves the standing watch free to deliver events.
func channelDiagnostics(out io.Writer) io.Writer {
	switch w := out.(type) {
	case *bytes.Buffer:
		return &diagnosticWriter{out: w}
	case *os.File:
		if info, err := w.Stat(); err == nil && info.Mode()&os.ModeNamedPipe != 0 {
			return &nonblockingDiagnostic{file: w}
		}
	}
	return nil
}

type nonblockingDiagnostic struct {
	mu   sync.Mutex
	file *os.File
}

func (w *nonblockingDiagnostic) Write(data []byte) (int, error) {
	if w.mu.TryLock() {
		defer w.mu.Unlock()
		if raw, err := w.file.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) {
				if flags, err := unix.FcntlInt(fd, unix.F_GETFL, 0); err == nil && flags&unix.O_NONBLOCK != 0 {
					_, _ = unix.Write(int(fd), data)
				}
			})
		}
	}
	return len(data), nil
}
