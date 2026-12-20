package storetest

import (
	"testing"

	closed "github.com/oberthci/oberth/internal/store/storetest"
)

// NewBaseline returns a private database path on each call.
// The builder runs once and must close the database before it returns.
func NewBaseline(build func(*testing.T, string)) func(*testing.T) string {
	return closed.New(build).Path
}
