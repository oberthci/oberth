package argojob

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

// ReadHoldInput bounds a piped command payload before dispatch. Production stdin
// is closable; cancellation closes that pipe and joins the close callback. Finite
// in-memory readers need no close operation.
func ReadHoldInput(ctx context.Context, in io.Reader) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	joined := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		if closer, ok := in.(io.Closer); ok {
			_ = closer.Close()
		}
		close(joined)
	})
	defer func() {
		if !stop() {
			<-joined
		}
	}()
	input, err := io.ReadAll(io.LimitReader(in, model.MaxHoldStdin+1))
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("command stdin timed out after 60 seconds")
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("command stdin was interrupted")
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read command stdin")
	}
	if len(input) > model.MaxHoldStdin {
		return nil, fmt.Errorf("command stdin exceeds 65536 bytes")
	}
	return input, nil
}
