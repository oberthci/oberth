package app_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/argojob"
)

func newTestExecutor(t testing.TB, c argojob.Config) *argojob.Executor {
	t.Helper()
	e := argojob.New(c)
	t.Cleanup(e.Shutdown)
	return e
}
