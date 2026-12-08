package argojob

import (
	"errors"
	"io"
	"syscall"
	"testing"
)

func TestHoldTaskDirectoryDisappearsDuringRead(t *testing.T) {
	for _, cause := range []error{syscall.ESRCH, syscall.ENOENT, syscall.EACCES, io.ErrUnexpectedEOF} {
		t.Run(cause.Error(), func(t *testing.T) {
			names, err := holdTaskNames(func(int) ([]string, error) { return nil, cause })
			if holdProcessGone(cause) {
				if len(names) != 0 || !errors.Is(err, io.EOF) {
					t.Fatal("exited task directory became a scan failure", names, err)
				}
			} else if !errors.Is(err, cause) {
				t.Fatal("real directory read failure was hidden", err)
			}
		})
	}
}
