package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"golang.org/x/sys/unix"
)

func TestChannelLeavesInheritedStderrBlocking(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		a, _ := pinnedMCPApplication(t)
		checkMode := inheritedChannelStderr(t, &a)
		if code := a.run(t.Context(), []string{"channel", "--profile", "missing"}); code != 1 {
			t.Fatalf("profile refusal returned %d", code)
		}
		checkMode("after profile refusal")
	})
	t.Run("watching", func(t *testing.T) {
		watching := make(chan struct{})
		b := fake.Bindings()
		h := &fake.Handler[apicontract.EventsWaitArgs, apicontract.EventResult]{}
		h.Run = func(ctx context.Context) (apicontract.EventResult, error) {
			_, _, calls := h.Observed()
			if calls == 1 {
				return apicontract.EventResult{}, nil
			}
			close(watching)
			<-ctx.Done()
			return apicontract.EventResult{}, ctx.Err()
		}
		b.EventsWait.Handler = h
		a, _ := boundMCPApplication(t, b)
		checkMode := inheritedChannelStderr(t, &a)
		_, stop := channelCommandPeer(t, a)
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-watching:
			checkMode("during standing watch")
		case <-timer.C:
			t.Error("channel never began a standing watch")
		}
		stop()
		checkMode("after channel exit")
	})
}

func inheritedChannelStderr(t *testing.T, a *application) func(string) {
	t.Helper()
	var pair [2]int
	if err := unix.Pipe(pair[:]); err != nil {
		t.Fatal(err)
	}
	reader := os.NewFile(uintptr(pair[0]), "stderr-reader")
	parent := os.NewFile(uintptr(pair[1]), "parent-stderr")
	t.Cleanup(func() { _ = reader.Close(); _ = parent.Close() })
	fd, err := unix.FcntlInt(uintptr(pair[1]), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		t.Fatal(err)
	}
	child := os.NewFile(uintptr(fd), "channel-stderr")
	t.Cleanup(func() { _ = child.Close() })
	a.diagnostic = child
	return func(when string) {
		t.Helper()
		flags, err := unix.FcntlInt(uintptr(pair[1]), unix.F_GETFL, 0)
		if err != nil || flags&unix.O_NONBLOCK != 0 {
			t.Errorf("parent stderr changed mode %s: flags %#x (%v)", when, flags, err)
		}
	}
}
