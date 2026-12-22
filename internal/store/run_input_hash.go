package store

import (
	"crypto/sha256"
	"database/sql/driver"
	"fmt"

	"modernc.org/sqlite"
)

// Hash the original value before it leaves SQLite. Cold retained projections
// and warm input checks must fingerprint the same bytes that Scan would return.
// VolatileArgs borrows BLOB input only for this call; the digest owns its bytes.
//
//nolint:gochecknoinits // Register the deterministic input function before opening any database.
func init() {
	sqlite.MustRegisterFunction("oberth_run_input_hash", &sqlite.FunctionImpl{
		NArgs: 1, Deterministic: true, VolatileArgs: true,
		Scalar: func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			var body []byte
			switch value := args[0].(type) {
			case nil:
			case []byte:
				body = value
			case string:
				body = []byte(value)
			default:
				body = fmt.Append(nil, value)
			}
			sum := sha256.Sum256(body)
			return sum[:], nil
		},
	})
}
