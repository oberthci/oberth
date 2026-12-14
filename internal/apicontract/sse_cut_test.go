package apicontract_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestSSEReadErrorPreservesCause(t *testing.T) {
	for _, cause := range []error{io.ErrUnexpectedEOF, syscall.ECONNRESET, context.Canceled, errors.New("permanent read failure")} {
		for _, prefix := range []string{"", "data: {", ": keepalive\n\n"} {
			frames := 0
			reader := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(cause))
			err := apicontract.ReadSSE(reader, 128, func(apicontract.SSEFrame) error { frames++; return nil })
			wantFrames := 0
			if strings.HasSuffix(prefix, "\n\n") {
				wantFrames = 1
			}
			if !errors.Is(err, cause) || errors.Is(err, apicontract.ErrReply) || frames != wantFrames {
				t.Fatalf("prefix=%q frames=%d want=%d cause=%v err=%v", prefix, frames, wantFrames, cause, err)
			}
		}
	}
}
