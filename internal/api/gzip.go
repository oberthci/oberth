package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"strings"
	"sync"
)

//nolint:gochecknoglobals // Writers are exclusively borrowed for one response and released for reuse or GC.
var jsonGzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

func gzipJSON(data []byte) []byte {
	var buf bytes.Buffer
	z := jsonGzipWriters.Get().(*gzip.Writer)
	z.Reset(&buf)
	_, _ = z.Write(data)
	_ = z.Close()
	// The pooled writer must not retain the response buffer.
	z.Reset(io.Discard)
	jsonGzipWriters.Put(z)
	return buf.Bytes()
}

// A small reply can skip compression only when identity is an acceptable coding.
func requiresGzip(header string) bool {
	wildcardExcluded := false
	for _, value := range strings.Split(header, ",") {
		coding, _, err := mime.ParseMediaType(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		if coding == "identity" {
			return !acceptsMedia([]string{header}, "identity")
		}
		if coding == "*" {
			wildcardExcluded = !acceptsMedia([]string{header}, "*")
		}
	}
	return wildcardExcluded
}
