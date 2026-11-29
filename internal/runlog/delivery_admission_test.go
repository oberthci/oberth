package runlog

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"
)

func TestArchiveRegistrationSQLWaitLeavesOtherWritersFree(t *testing.T) {
	s, o := archiveStore(t)
	requireArchiveOK(t, s.Append(t.Context(), "other", nil))
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	o.unknownBlock = func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	requireArchiveOK(t, os.Chmod(s.directory, 0500))
	t.Cleanup(func() { _ = os.Chmod(s.directory, 0700) })
	done := make(chan error, 1)
	go func() {
		finish, err := s.BeginDelivery(t.Context(), "run")
		if err == nil {
			finish()
		}
		done <- err
	}()
	<-entered
	requireArchiveOK(t, os.Chmod(s.directory, 0700))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	requireArchiveOK(t, s.Append(ctx, "other", []byte("continues before SQL release")))
	unblock()
	requireArchiveOK(t, <-done)
}
