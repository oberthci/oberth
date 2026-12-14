package store

import (
	"database/sql/driver"
	"strings"

	"modernc.org/sqlite"
)

// SQLite's lower() folds ASCII only; list predicates also need Unicode case matching.
//
//nolint:gochecknoinits // Register the deterministic read function before any database opens.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("oberth_contains_fold", -1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if len(args) < 2 {
			return int64(0), nil
		}
		query, _ := args[0].(string)
		query = strings.ToLower(query)
		for _, value := range args[1:] {
			text, _ := value.(string)
			if strings.Contains(strings.ToLower(text), query) {
				return int64(1), nil
			}
		}
		return int64(0), nil
	})
}
