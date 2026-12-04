package argojob

import (
	"context"
	"io"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (e *Executor) execHold(ctx context.Context, request ExecRequest) error {
	tail := &holdTail{out: io.Discard}
	request.Err = io.MultiWriter(request.Err, tail)
	err := e.config.Pods.Exec(ctx, request)
	if tail.frames > 1 {
		return publicerr.New(publicerr.InvalidTransition, "hold reply malformed", model.HoldAbandonRemedy, nil)
	}
	return err
}

// holdStderr reverses the client's colon/backslash escaping before applying the
// output budget. Escapes may straddle writes as the bounded reply tail spills.
type holdStderr struct {
	out     io.Writer
	escaped bool
}

func (w *holdStderr) Write(p []byte) (int, error) {
	decoded := make([]byte, 0, len(p))
	for _, b := range p {
		if !w.escaped && b == '\\' {
			w.escaped = true
			continue
		}
		decoded = append(decoded, b)
		w.escaped = false
	}
	_, err := w.out.Write(decoded)
	return len(p), err
}
