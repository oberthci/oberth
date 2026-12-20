package store

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"unicode/utf8"

	"modernc.org/sqlite"
)

//nolint:gochecknoinits // Register the deterministic read function before any database opens.
func init() {
	sqlite.MustRegisterFunction("oberth_reason_free_json", &sqlite.FunctionImpl{
		NArgs:         1,
		Deterministic: true,
		VolatileArgs:  true, // Inspect the SQLite buffer synchronously and return only a bool.
		Scalar: func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			body, ok := args[0].([]byte)
			return args[0] == nil || ok && reasonFreeJSON(body), nil
		},
	})
}

// Absence of both the literal name and any escape rules out a matching key.
// Only skip JSON we can validate without building a parsed representation,
// so malformed records still go through SQLite's usual error path.
func reasonFreeJSON(body []byte) bool {
	// SQLite refuses JSON text nested more than 1000 levels. Counting all
	// opening delimiters conservatively bounds the depth, including in strings.
	const sqliteJSONDepth = 1000
	return !bytes.Contains(body, []byte("credential_reason")) &&
		bytes.IndexByte(body, '\\') < 0 &&
		bytes.Count(body, []byte{'{'})+bytes.Count(body, []byte{'['}) <= sqliteJSONDepth &&
		utf8.Valid(body) && json.Valid(body)
}
