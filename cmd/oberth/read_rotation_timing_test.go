package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestReadRotationGraceDeadline(t *testing.T) {
	f := newReadRotationFixture(t, "unchanged")
	synctest.Test(t, func(t *testing.T) {
		f.app.config.Now = time.Now //nolint:forbidigo // synctest owns the timer clock.
		f.app.config.Wait = nil
		session := &flowSession{app: f.app, ctx: t.Context()}
		defer session.close()
		if err := session.read(t.Context(), func(context.Context) error { return nil }, false); err != nil {
			t.Fatal(err)
		}
		original := publicerr.New(publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate.", nil)
		start := f.app.config.Time()
		err := session.read(t.Context(), func(context.Context) error { return original }, false)
		if !errors.Is(err, original) || f.app.config.Time().Sub(start) != 5*time.Second {
			t.Fatal("grace changed refusal", err, f.app.config.Time().Sub(start))
		}
	})
}

func TestReadRotationKeepsAcceptedLongPoll(t *testing.T) {
	f := newReadRotationFixture(t, "server first")
	synctest.Test(t, func(t *testing.T) {
		f.app.config.Now = time.Now //nolint:forbidigo // synctest owns the poll and grace clocks.
		f.app.config.Wait = nil
		session := &flowSession{app: f.app, ctx: t.Context()}
		defer session.close()
		if err := session.read(t.Context(), func(context.Context) error { return nil }, false); err != nil {
			t.Fatal(err)
		}
		start := f.app.config.Time()
		go func() { <-time.After(3 * time.Second); f.publish(2) }()
		calls := 0
		err := session.read(t.Context(), func(ctx context.Context) error {
			calls++
			if calls == 1 {
				return publicerr.New(publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate.", nil)
			}
			return f.app.config.WaitFor(ctx, 20*time.Second)
		}, false)
		if err != nil || calls != 2 || f.app.config.Time().Sub(start) < 23*time.Second {
			t.Fatal("renewed poll lost its response allowance", err, calls, f.app.config.Time().Sub(start))
		}
	})
}
