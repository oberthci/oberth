package assistpatch

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
)

const (
	FileBoundsReason  = "patch exceeds file size"
	TotalBoundsReason = "patch exceeds total bytes"
	CountBoundsReason = "patch exceeds file count"
)

func boundRefusal(reason, path string, size, limit int64) error {
	unit := "bytes"
	if reason == CountBoundsReason {
		unit = "files"
	}
	e := publicerr.Classify(Refuse(reason))
	// A quoted path stays one line and cannot inject a helper reply marker.
	name := strings.ReplaceAll(strconv.Quote(path), ":", `\x3a`)
	e.Detail = fmt.Sprintf("%s: %d %s; limit %d %s.", name, size, unit, limit, unit)
	if reason == TotalBoundsReason {
		e.Detail = fmt.Sprintf("After %s: total %d bytes; limit %d bytes.", name, size, limit)
	}
	return e
}

func fileBounds(path string, size int64) error {
	if size > MaxFile {
		return boundRefusal(FileBoundsReason, path, size, MaxFile)
	}
	return nil
}

func totalBounds(path string, size int) error {
	if size > MaxBytes {
		return boundRefusal(TotalBoundsReason, path, int64(size), MaxBytes)
	}
	return nil
}

func countBounds(path string, size int) error {
	if size > MaxFiles {
		return boundRefusal(CountBoundsReason, path, int64(size), MaxFiles)
	}
	return nil
}

func readBoundedText(r io.Reader, path string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxFile+1))
	if err != nil {
		return nil, Unavailable()
	}
	if err := fileBounds(path, int64(len(b))); err != nil {
		return nil, err
	}
	if !text(b) {
		return nil, Refuse("patch includes binary files")
	}
	return b, nil
}
