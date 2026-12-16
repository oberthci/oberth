package argojob_test

import (
	"bytes"
	"runtime"
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func newTestExecutor(t testing.TB, c argojob.Config) *argojob.Executor {
	t.Helper()
	e := argojob.New(c)
	t.Cleanup(e.Shutdown)
	return e
}

func queueGoroutines() int {
	for size := 4096; ; size *= 2 {
		stack := make([]byte, size)
		n := runtime.Stack(stack, true)
		if n < len(stack) {
			return bytes.Count(stack[:n], []byte(".waitingLoop("))
		}
	}
}
