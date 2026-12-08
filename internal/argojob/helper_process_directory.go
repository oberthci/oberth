package argojob

import (
	"errors"
	"io"
	"os"
	"syscall"
)

func holdProcessGone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

func holdTaskNames(read func(int) ([]string, error)) ([]string, error) {
	names, err := read(128)
	// A process can be reaped after task-directory open but before getdents.
	if holdProcessGone(err) {
		return nil, io.EOF
	}
	return names, err
}
