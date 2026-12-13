package argojob

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
)

func TestHoldHelperStdinCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, w := io.Pipe()
		defer p.Close()
		defer w.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan int, 1)
		go func() {
			done <- (holdRuntime{}).client(ctx, []string{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "test", "--stdin", "true", "--", "cat"}, HoldIO{In: p, Out: io.Discard, Err: io.Discard})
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
		t.Fatal("helper still waits for stdin after cancellation")
	})
}

func TestHoldStdinBlockedCallerDoesNotBlockAnother(t *testing.T) {
	o, _, _ := testHoldOwner(t)
	p, w := io.Pipe()
	defer p.Close()
	defer w.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := make(chan int, 1)
	args := []string{"exec", "--pod-uid", "uid", "--generation", "1", "--operation-id", "first", "--stdin", "true", "--", "cat"}
	go func() { first <- o.runtime.client(ctx, args, HoldIO{In: p, Out: io.Discard, Err: io.Discard}) }()
	if _, err := w.Write([]byte("unfinished")); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	args = append([]string(nil), args...)
	args[6] = "second"
	code := o.runtime.client(t.Context(), args, HoldIO{In: strings.NewReader("second"), Out: &output, Err: io.Discard})
	cancel()
	<-first
	if code != 0 || output.String() != "second" {
		t.Fatal("other caller blocked or mixed input", code, output.String())
	}
}
