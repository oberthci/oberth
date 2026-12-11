package argojob

import "io"

func (r holdCommandResult) reportCleanup(w io.Writer) {
	if r.cleanupErr != nil {
		holdDiagnostic(w, r.code, r.cleanupErr)
	}
}

// Diagnostic backpressure must not reach the hold owner. One writer and one
// pending message bound the work even when the sink stalls across many reruns.
type holdDiagnostics chan []byte

func newHoldDiagnostics(w io.Writer) holdDiagnostics {
	d := make(holdDiagnostics, 1)
	go func() {
		for line := range d {
			_, _ = w.Write(line)
		}
	}()
	return d
}

// The owner is the only sender. Replace a queued stale notice with the latest
// lifecycle notice, so expiry does not disappear behind an earlier failure.
func (d holdDiagnostics) Write(p []byte) (int, error) {
	line := append([]byte(nil), p...)
	select {
	case d <- line:
		return len(p), nil
	default:
	}
	select {
	case <-d:
	default:
	}
	d <- line
	return len(p), nil
}
