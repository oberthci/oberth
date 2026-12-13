package runlog

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	failureLinesBytes  = 4 << 10
	failureLinesCount  = 40
	failureLinesHeader = "Earlier failure lines:\n"
)

type failureTail struct {
	body  []byte
	start int64
}

type failureSource struct {
	io.ReaderAt
	spans []span
	read  int64
}

func (s *failureSource) ReadAt(p []byte, offset int64) (int, error) {
	n, err := s.ReaderAt.ReadAt(p, offset)
	s.read += int64(n)
	return n, err
}

type failureLines struct {
	lines   []string
	bytes   int
	omitted int64
	full    bool
}

type failureRecord struct {
	line, suffix []byte
	marked, long bool
}

func (r *failureRecord) append(fragment []byte) {
	boundary := append(r.suffix, fragment[:min(len(fragment), 8)]...)
	r.marked = r.marked || HasFailureMarker(fragment) || HasFailureMarker(boundary)
	r.suffix = append(r.suffix[:0], fragment[max(0, len(fragment)-8):]...)
	if len(r.line)+len(fragment) > failureLinesBytes {
		r.long = true
	} else if !r.long {
		r.line = append(r.line, fragment...)
	}
}

// HasFailureMarker recognizes text hints only; it never classifies a step or its status.
func HasFailureMarker(line []byte) bool {
	for _, marker := range []string{"--- FAIL:", "FAIL\t", "panic:", "FAILED", "Error:", "error:"} {
		if bytes.Contains(line, []byte(marker)) {
			return true
		}
	}
	return false
}

// earlierFailureLines streams only selected spans preceding the unchanged tail.
// Its buffers and retained lines have fixed bounds, even for giant records.
func earlierFailureLines(ctx context.Context, source io.ReaderAt, spans []span, tail failureTail) (string, int64, error) {
	var found failureLines
	counted := &failureSource{ReaderAt: source}
	duplicates := tailFailureLines(tail.body)
	for _, part := range spans {
		end := min(part.end, tail.start)
		if end <= part.start {
			continue
		}
		reader := bufio.NewReaderSize(io.NewSectionReader(counted, part.start, end-part.start), failureLinesBytes)
		before := counted.read
		if err := found.scan(ctx, reader, duplicates); err != nil {
			return "", counted.read, err
		}
		if counted.read-before != end-part.start {
			return "", counted.read, storage(retainedLogBytesAreUnavailableReason, io.ErrUnexpectedEOF)
		}
	}
	return found.text(), counted.read, nil
}

func addEarlierFailures(ctx context.Context, source failureSource, body []byte, meta *Meta) error {
	if len(source.spans) == 0 {
		return nil
	}
	start := source.spans[len(source.spans)-1].end
	if len(meta.LineOffsets) > 0 {
		start = meta.LineOffsets[0]
	}
	earlier, scanned, err := earlierFailureLines(ctx, source.ReaderAt, source.spans, failureTail{body, start})
	meta.ScannedBytes += scanned
	meta.ScanLimitBytes += meta.Bytes
	if earlier != "" {
		if meta.Detail == "" {
			meta.Detail = strings.TrimSuffix(earlier, "\n")
		} else {
			meta.Detail = earlier + meta.Detail
		}
	}
	return err
}

func (f *failureLines) scan(ctx context.Context, reader *bufio.Reader, duplicates map[string]struct{}) error {
	var record failureRecord
	for {
		if err := ctx.Err(); err != nil {
			return storage(logOperationCanceledReason, err)
		}
		fragment, err := reader.ReadSlice('\n')
		record.append(fragment)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return storage(retainedLogBytesAreUnavailableReason, err)
		}
		text := strings.ToValidUTF8(strings.TrimSuffix(string(record.line), "\n"), "�")
		_, duplicate := duplicates[text]
		if record.marked && (record.long || !duplicate) {
			f.add(text, record.long)
		}
		if err != nil {
			return nil
		}
		record = failureRecord{line: record.line[:0], suffix: record.suffix[:0]}
	}
}

// The tail is already bounded by MaxScanBytes. Index only its failure lines so
// repeated early markers take constant lookup time, independent of log length.
func tailFailureLines(tail []byte) map[string]struct{} {
	lines := make(map[string]struct{})
	for len(tail) > 0 {
		record, rest, _ := bytes.Cut(tail, []byte("\n"))
		if len(record) < failureLinesBytes && HasFailureMarker(record) {
			lines[string(record)] = struct{}{}
		}
		tail = rest
	}
	return lines
}

func (f *failureLines) add(line string, long bool) {
	if long || f.full {
		f.omitted++
		return
	}
	text := line + "\n"
	if len(f.lines)+1 >= failureLinesCount || len(failureLinesHeader)+f.bytes+len(text) > failureLinesBytes {
		f.full = true
		f.omitted++
		return
	}
	f.lines = append(f.lines, text)
	f.bytes += len(text)
}

func (f *failureLines) text() string {
	if len(f.lines) == 0 && f.omitted == 0 {
		return ""
	}
	omission := ""
	if f.omitted > 0 {
		for {
			omission = fmt.Sprintf("%d more failure lines omitted.\n", f.omitted)
			if len(failureLinesHeader)+f.bytes+len(omission) <= failureLinesBytes && len(f.lines)+2 <= failureLinesCount {
				break
			}
			last := len(f.lines) - 1
			f.bytes -= len(f.lines[last])
			f.lines = f.lines[:last]
			f.omitted++
		}
	}
	return failureLinesHeader + strings.Join(f.lines, "") + omission
}
