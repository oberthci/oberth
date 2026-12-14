package main

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"k8s.io/utils/clock"
)

func TestSourceFirstPageWaitsForDeliveryWithinBound(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "delayed"}[delayed], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkFirstSourcePage(t, delayed) })
		})
	}
}

func checkFirstSourcePage(t *testing.T, delayed bool) {
	t.Helper()
	var sessions sourceSessions
	defer sessions.closeRun("")
	source, writer := io.Pipe()
	defer writer.Close()
	ctx := apicontract.WithNativeLogReservation(t.Context(), func() (func(), error) { return func() {}, nil })
	read := testSourceRead()
	session, err := sessions.session(ctx, read, func(context.Context, bool) (io.ReadCloser, error) { return source, nil })
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	if delayed {
		want = "available line\n"
		go func() {
			(clock.RealClock{}).Sleep(300 * time.Millisecond)
			_, _ = io.WriteString(writer, "available line\n")
		}()
	}
	started := (clock.RealClock{}).Now()
	page, err := session.page(ctx, read, nil)
	if err != nil || page.Content != want || !page.Meta.Follow || (clock.RealClock{}).Since(started) > time.Second {
		t.Fatal(page, err, (clock.RealClock{}).Since(started))
	}
	if !delayed && (clock.RealClock{}).Since(started) != time.Second {
		t.Fatal("first-read wait did not use its bound", (clock.RealClock{}).Since(started))
	}
}
