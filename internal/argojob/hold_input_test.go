package argojob

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestHoldInputDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, w := io.Pipe()
		defer p.Close()
		defer w.Close()
		start := time.Now() //nolint:forbidigo // synctest owns the clock.
		body, err := ReadHoldInput(t.Context(), p)
		elapsed := time.Since(start) //nolint:forbidigo // synctest measures the deadline.
		if err == nil || !strings.Contains(err.Error(), "60 seconds") || elapsed != time.Minute || len(body) != 0 {
			t.Fatal("input deadline", elapsed, err)
		}
	})
}

type failedHoldInput struct{}

func (failedHoldInput) Read([]byte) (int, error) { return 0, errors.New("private input diagnostic") }

func TestHoldInputDoesNotExposeReadError(t *testing.T) {
	body, err := ReadHoldInput(context.Background(), failedHoldInput{})
	if len(body) != 0 || err == nil || err.Error() != "cannot read command stdin" {
		t.Fatal("input error was not private", err)
	}
}
