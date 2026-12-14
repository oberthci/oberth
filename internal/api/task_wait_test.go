package api

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestTaskDrainBeforeIdleEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		server := &Server{drain: make(chan struct{})}
		wait := &taskGetWait{server: server, cancel: cancel}
		server.draining.Store(true)
		close(server.drain)
		if wait.wait(ctx, make(chan struct{}), nil) {
			t.Fatal("drain requested another evaluation")
		}
		wait.drain()
		if ctx.Err() == nil {
			t.Fatal("drain during evaluation was classified as idle")
		}
	})
}

func TestTaskDrainAfterIdleWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		server := &Server{drain: make(chan struct{})}
		wait := &taskGetWait{server: server, cancel: cancel}
		changed := make(chan struct{})
		close(changed)
		if !wait.wait(ctx, changed, nil) {
			t.Fatal("change was not evaluated")
		}
		server.draining.Store(true)
		close(server.drain)
		wait.drain()
		if ctx.Err() == nil {
			t.Fatal("drain after wake did not cancel evaluation")
		}
	})
}
