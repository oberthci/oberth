package client

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestChannelFirstStartWithNativeStderr(t *testing.T) {
	t.Run("log-file", func(t *testing.T) {
		file, err := os.CreateTemp(t.TempDir(), "channel.log")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		startChannelWithStderr(t, file)
		waitForChannelLog(t, file.Name())
	})
	for _, kind := range []string{"pipe", "pollable-pipe", "socket", "full-pipe", "full-socket"} {
		t.Run(kind, func(t *testing.T) { checkChannelStderrStream(t, kind) })
	}
}

func checkChannelStderrStream(t *testing.T, kind string) {
	t.Helper()
	reader, writer := channelStderrPair(t, kind)
	defer reader.Close()
	defer writer.Close()
	full := strings.HasPrefix(kind, "full-")
	if full {
		fillChannelStderr(t, writer)
	}
	p := startChannelWithStderr(t, writer)
	if !full {
		checkChannelStderrLine(t, reader)
	}
	if err := p.input.Close(); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case err := <-p.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("channel shutdown waited for stderr")
	}
}

const skippedChannelHistory = "Channel history through event 1 skipped\n"

func startChannelWithStderr(t *testing.T, writer *os.File) *bridgePeer {
	t.Helper()
	cfg, arrive := firstChannelStartConfig(t)
	cfg.Diagnostic = writer
	p := startChannelPeer(t, cfg)
	arrive()
	frame, err := p.nextFrame(10 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	checkFirstLiveChannelEvent(t, frame)
	return p
}

func channelStderrPair(t *testing.T, kind string) (*os.File, *os.File) {
	t.Helper()
	var pair [2]int
	var err error
	if kind == "pollable-pipe" {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		return r, w
	}
	if strings.HasSuffix(kind, "socket") {
		pair, err = unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	} else {
		err = unix.Pipe(pair[:])
	}
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(pair[0]), "stderr-reader"), os.NewFile(uintptr(pair[1]), "stderr-writer")
}

func fillChannelStderr(t *testing.T, file *os.File) {
	t.Helper()
	fd := int(file.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	for size := 4096; size >= 1; size /= 2 {
		buf := make([]byte, size)
		for {
			if _, err := unix.Write(fd, buf); errors.Is(err, unix.EAGAIN) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		t.Fatal(err)
	}
}

func checkChannelStderrLine(t *testing.T, reader *os.File) {
	t.Helper()
	ready := []unix.PollFd{{Fd: int32(reader.Fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(ready, 5000)
	if err != nil || n != 1 {
		t.Fatalf("missing skipped-history line on %s: %v", reader.Name(), err)
	}
	buf := make([]byte, 128)
	n, err = reader.Read(buf)
	if err != nil || string(buf[:n]) != skippedChannelHistory {
		t.Fatalf("diagnostic = %q (%v), want %q", buf[:n], err, skippedChannelHistory)
	}
}

func waitForChannelLog(t *testing.T, path string) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) == skippedChannelHistory {
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("diagnostic = %q, want %q", data, skippedChannelHistory)
		case <-ticker.C:
		}
	}
}
