package main

import (
	"context"
	"github.com/oberthci/oberth/internal/api/fake"
	"io"
	"testing"
	"testing/synctest"
)

func TestHoldStdinCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, _, _ := fixture(t, fake.Bindings())
		p, w := io.Pipe()
		defer p.Close()
		defer w.Close()
		a.in = p
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan int, 1)
		go func() {
			done <- a.run(ctx, []string{"run", "hold", "exec", "--id", "deadbeef", "--argv", `["cat"]`, "--stdin"})
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case <-done:
			return
		default:
		}
		w.Close()
		<-done
		t.Fatal("CLI still waits for stdin after cancellation")
	})
}
