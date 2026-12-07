package store

import (
	"errors"
	"fmt"
	"time"
)

const (
	statsPageSize = 128
	statsMaxRows  = 100000
	statsMaxBytes = 64 << 20
	statsRowBytes = 1 << 20
	statsTimeout  = 5 * time.Second
)

var errStatsBudget = errors.New("budget reached")

// statsBudget bounds work and source payload, including widened-window rows.
// SQL truncates each payload before it crosses the driver boundary. JSON heap
// use is O(statsMaxBytes + statsMaxRows); pages release native evidence promptly.
type statsBudget struct{ rows, bytes int }

func (b *statsBudget) take(payloads ...string) error {
	if b.rows >= statsMaxRows {
		return fmt.Errorf("request rows: %w", errStatsBudget)
	}
	for _, raw := range payloads {
		if len(raw) > statsRowBytes {
			return fmt.Errorf("row payload: %w", errStatsBudget)
		}
		if len(raw) > statsMaxBytes-b.bytes {
			return fmt.Errorf("request payload: %w", errStatsBudget)
		}
		b.bytes += len(raw)
	}
	b.rows++
	return nil
}

// SQLite substr on a BLOB counts bytes, so multibyte text cannot bypass the cap.
func statsPayload(expression string) string {
	return fmt.Sprintf("substr(CAST(%s AS BLOB),1,%d)", expression, statsRowBytes+1)
}
