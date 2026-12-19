package client

import (
	"bytes"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func bridgeDiagnostics(out io.Writer, channel bool) (io.Writer, func()) {
	if channel {
		return channelDiagnostics(out)
	}
	if out != nil {
		return &diagnosticWriter{out: out}, nil
	}
	return nil, nil
}

func channelDiagnostics(out io.Writer) (io.Writer, func()) {
	switch w := out.(type) {
	case *bytes.Buffer:
		return &diagnosticWriter{out: w}, nil
	case *os.File:
		return fileDiagnostic(w)
	}
	return nil, nil
}

// One worker owns the duplicate. A blocked write cannot hold up the watch or
// bridge shutdown, and later diagnostics are dropped if its queue is full.
func fileDiagnostic(out *os.File) (io.Writer, func()) {
	raw, err := out.SyscallConn()
	if err != nil {
		return nil, nil
	}
	var file *os.File
	_ = raw.Control(func(fd uintptr) {
		// The open file description is shared with the launcher. Keep its flags.
		if copyFD, err := unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 3); err == nil {
			file = os.NewFile(uintptr(copyFD), out.Name())
		}
	})
	if file == nil {
		return nil, nil
	}
	pending := diagnosticQueue(make(chan string, 1))
	go func() {
		defer file.Close()
		for line := range pending {
			_, _ = file.WriteString(line)
		}
	}()
	return pending, func() { close(pending) }
}

type diagnosticQueue chan string

func (q diagnosticQueue) Write(data []byte) (int, error) {
	select {
	case q <- string(data):
	default:
	}
	return len(data), nil
}
