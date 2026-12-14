package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestReadRotationKeepsRenewedLongPoll(t *testing.T) {
	f := newReadRotationFixture(t, "file first")
	synctest.Test(t, func(t *testing.T) {
		f.app.config.Now = time.Now //nolint:forbidigo // synctest owns the poll clock.
		f.app.config.Wait = nil
		session := &flowSession{app: f.app, ctx: t.Context()}
		defer session.close()
		start := f.app.config.Time()
		calls := 0
		err := session.read(t.Context(), func(ctx context.Context) error {
			calls++
			if calls == 1 {
				f.publish(2)
				return publicerr.New(publicerr.Forbidden, "Caller credentials are invalid.", "Reconnect with a current bearer or verified client certificate.", nil)
			}
			return f.app.config.WaitFor(ctx, 20*time.Second)
		}, false)
		if err != nil || calls != 2 || f.app.config.Time().Sub(start) != 20*time.Second {
			t.Fatal("renewed poll lost its response allowance", err, calls, f.app.config.Time().Sub(start))
		}
	})
}
