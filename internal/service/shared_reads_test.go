package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type sharedTestEvents struct {
	EventStore
	hub stateport.ChangeHub
}

func TestObserverReadSharingCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		life, stop := context.WithCancel(t.Context())
		defer stop()
		s := &Service{ctx: life, cancel: stop, c: Config{Events: &sharedTestEvents{}}}
		var group readGroup[int]
		var reads, copies atomic.Int64
		cloning, release := make(chan struct{}), make(chan struct{})
		query := sharedQuery[int]{key: "completed", read: func(context.Context) (int, error) { reads.Add(1); return 1, nil },
			clone: func(n int) int {
				if copies.Add(1) == 1 {
					close(cloning)
					<-release
				}
				return n
			},
			complete: func(int) bool { return false },
		}
		done := make(chan error, 2)
		go func() { _, err := sharedRead(t.Context(), s, &group, query); done <- err }()
		<-cloning
		go func() { _, err := sharedRead(t.Context(), s, &group, query); done <- err }()
		synctest.Wait()
		count := reads.Load()
		close(release)
		synctest.Wait()
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if count != 2 {
			t.Fatal("completed result remained available to a new consumer", count)
		}
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func (e *sharedTestEvents) Subscribe(scope stateport.ChangeScope) stateport.Subscription {
	return e.hub.Subscribe(scope)
}

func TestObserverReadSharingLifetime(t *testing.T) {
	for _, ending := range []string{"cancel-all", "deadline", "shutdown"} {
		t.Run(ending, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkSharingLifetime(t, ending) })
		})
	}
}

func checkSharingLifetime(t *testing.T, ending string) {
	t.Helper()
	life, stop := context.WithCancel(t.Context())
	defer stop()
	s := &Service{ctx: life, cancel: stop, c: Config{Events: &sharedTestEvents{}}}
	var group readGroup[int]
	query := sharedQuery[int]{key: "bounded", read: func(ctx context.Context) (int, error) { <-ctx.Done(); return 0, ctx.Err() }, clone: func(n int) int { return n }, complete: func(int) bool { return false }}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := sharedRead(ctx, s, &group, query); done <- err }()
	}
	synctest.Wait()
	group.mu.Lock()
	count := len(group.active)
	group.mu.Unlock()
	if count != 1 {
		t.Fatal("reads were not shared")
	}
	endSharedRead(t, s, ending, cancel)
	synctest.Wait()
	checkSharedReadErrors(t, ending, done)
	group.mu.Lock()
	count = len(group.active)
	group.mu.Unlock()
	if count != 0 {
		t.Fatal("abandoned read remained registered")
	}
	if err := s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func endSharedRead(t *testing.T, s *Service, ending string, cancel context.CancelFunc) {
	t.Helper()
	switch ending {
	case "cancel-all":
		cancel()
	case "deadline":
		<-time.After(10 * time.Second)
	case "shutdown":
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func checkSharedReadErrors(t *testing.T, ending string, done <-chan error) {
	t.Helper()
	for range 2 {
		var err error
		select {
		case err = <-done:
		default:
			t.Fatal("read did not settle within its lifetime")
		}
		var problem *publicerr.Error
		if ending == "shutdown" && errors.As(err, &problem) && problem.Code() == publicerr.Unavailable {
			continue
		}
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	}
}

func TestObserverReadSharingExpiredResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		life, stop := context.WithCancel(t.Context())
		defer stop()
		s := &Service{ctx: life, cancel: stop, c: Config{Events: &sharedTestEvents{}}}
		var group readGroup[int]
		query := sharedQuery[int]{key: "expired", read: func(ctx context.Context) (int, error) {
			<-ctx.Done()
			return 7, nil
		}, clone: func(n int) int { return n }, complete: func(int) bool { return false }}
		value, err := sharedRead(t.Context(), s, &group, query)
		if value != 0 || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("successful store read escaped the flight deadline", value, err)
		}
		if err := s.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}
