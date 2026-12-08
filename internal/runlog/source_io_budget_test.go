package runlog

import (
	"strings"
	"testing"
)

type countedSourceRead struct {
	r     *strings.Reader
	bytes int64
}

func (r *countedSourceRead) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	r.bytes += int64(n)
	return n, err
}
func TestSourcePollReadsOnlyBoundedWindow(t *testing.T) {
	prefix := strings.Repeat("x\n", int(MaxScanBytes))
	source := &countedSourceRead{r: strings.NewReader(prefix + "new\n")}
	body, meta, err := ReadSource(t.Context(), source, Filter{ByteOffset: new(int64(len(prefix)))}, false)
	t.Logf("returned_bytes=%d native_bytes_read=%d reported_scanned=%d limit=%d", len(body), source.bytes, meta.ScannedBytes, MaxScanBytes)
	if err != nil || string(body) != "new\n" {
		t.Fatal("wrong bounded window", string(body), err)
	}
	if source.bytes > MaxScanBytes {
		t.Fatalf("one source poll re-read the entire historical prefix: bytes=%d bound=%d", source.bytes, MaxScanBytes)
	}
}

func (r *countedSourceRead) ReadAt(p []byte, offset int64) (int, error) {
	n, err := r.r.ReadAt(p, offset)
	r.bytes += int64(n)
	return n, err
}
