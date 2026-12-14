package main

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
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
			time.Sleep(300 * time.Millisecond)
			_, _ = io.WriteString(writer, "available line\n")
		}()
	}
	started := time.Now()
	page, err := session.page(ctx, read, nil)
	if err != nil || page.Content != want || !page.Meta.Follow || time.Since(started) > time.Second {
		t.Fatal(page, err, time.Since(started))
	}
	if !delayed && time.Since(started) != time.Second {
		t.Fatal("first-read wait did not use its bound", time.Since(started))
	}
}
