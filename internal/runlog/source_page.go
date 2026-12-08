package runlog

import (
	"bytes"
	"context"
	"io"
	"os"
	"slices"
)

// OpenSource reconstructs one physical source without server-authored banners.
// Only the latest source generation participates in native-cursor continuation.
func (s *Store) OpenSource(ctx context.Context, id string, entry ContainerLog) (io.ReadCloser, error) {
	request := ReadRequest{Selector: Selector{NodeID: entry.NodeID, Container: entry.Container}, SourcePodUID: entry.PodUID}
	file, view, err := s.snapshot(ctx, id, request)
	if err != nil {
		return nil, err
	}
	var parts []span
	left := view.followSkipBytes
	for i := len(view.spans) - 1; i >= 0 && left > 0; i-- {
		part := view.spans[i]
		if slices.Contains(view.banners, part) {
			continue
		}
		part.start = max(part.start, part.end-left)
		left -= part.end - part.start
		parts = append(parts, part)
	}
	slices.Reverse(parts)
	size := int64(0)
	for _, part := range parts {
		size += part.end - part.start
	}
	owner := &storedStream{ctx: ctx, file: file, store: s}
	return &sourceReader{SectionReader: io.NewSectionReader(sourceSpans{file: file, parts: parts}, 0, size), close: owner.Close}, nil
}

// Leave room for JSON escaping and the RPC display alongside the log bytes.
const maxSourcePageBytes = MaxScanBytes / 8

// ReadSource pages a positioned native window or a random-access source. It
// never consumes a historical prefix. ReaderAt supplies boundary verification;
// a positioned reader starts at the caller's known record or continuation edge.
// An unfinished line waits for its newline; completion flushes its fragment.
func ReadSource(ctx context.Context, source io.Reader, filter Filter, complete bool) ([]byte, Meta, error) {
	if _, err := pattern(filter); err != nil {
		return nil, Meta{}, err
	}
	offset := int64(0)
	if filter.ByteOffset != nil {
		offset = *filter.ByteOffset
	}
	base := offset
	wholeStart := offset
	if at, ok := source.(io.ReaderAt); ok {
		base = max(int64(0), offset-1)
		wholeStart = 0
		if retained, ok := source.(*sourceReader); ok {
			continues, err := retained.continuesAt(ctx, offset)
			if err != nil {
				return nil, Meta{}, err
			}
			if continues {
				wholeStart = offset
			}
		}
		source = io.NewSectionReader(at, base, maxSourcePageBytes)
	}
	data, err := io.ReadAll(io.LimitReader(source, maxSourcePageBytes))
	if err != nil {
		return nil, Meta{}, err
	}
	end, bounded := sourceWindowEnd(data, base, offset, complete)
	filter.Tail = false
	body, meta, err := scan(ctx, sourceWindow{ReaderAt: bytes.NewReader(data), base: base}, []span{{wholeStart, end}}, filter)
	if bounded {
		meta.ScanComplete, meta.BytesExact, meta.LineNumbers = false, false, nil
		finishWindow([]span{{wholeStart, end}}, filter, &meta)
	}
	meta.SourceOffset = max(offset, meta.NextByteOffset)
	meta.NextByteOffset, meta.EndByteOffset, meta.LineOffsets, meta.LineNumbers, meta.RecordSizes = 0, 0, nil, nil, nil
	meta.LivePreview = true
	meta.HasMore = meta.HasMore || bounded
	return body, meta, err
}

type sourceWindow struct {
	io.ReaderAt
	base int64
}

func (w sourceWindow) ReadAt(p []byte, offset int64) (int, error) {
	return w.ReaderAt.ReadAt(p, offset-w.base)
}

func sourceWindowEnd(data []byte, base, offset int64, complete bool) (int64, bool) {
	end := base + int64(len(data))
	bounded := int64(len(data)) == maxSourcePageBytes
	if len(data) > 0 && data[len(data)-1] != '\n' && (!complete || bounded) {
		last := bytes.LastIndexByte(data, '\n') + 1
		if last > int(offset-base) || len(data) <= maxRecordBytes {
			end = base + int64(last)
		}
	}
	return end, bounded
}

type sourceReader struct {
	*io.SectionReader
	close func() error
}

func (s *sourceReader) Close() error { return s.close() }

// A span edge continues only a fragment the retained scanner could deliver.
func (s *sourceReader) continuesAt(ctx context.Context, offset int64) (bool, error) {
	source, _, _ := s.Outer()
	start := int64(0)
	for _, part := range source.(sourceSpans).parts {
		end := start + part.end - part.start
		if end == offset {
			body, _, err := scan(ctx, s, []span{{start, end}}, Filter{ByteOffset: new(max(start, end-maxRecordBytes-1))})
			return len(body) > 0 && body[len(body)-1] != '\n', err
		}
		start = end
	}
	return false, nil
}

type sourceSpans struct {
	file  *os.File
	parts []span
}

func (s sourceSpans) ReadAt(p []byte, offset int64) (int, error) {
	total := 0
	for _, part := range s.parts {
		size := part.end - part.start
		if offset >= size {
			offset -= size
			continue
		}
		wanted := min(int64(len(p)), size-offset)
		n, err := s.file.ReadAt(p[:wanted], part.start+offset)
		total += n
		p = p[n:]
		if err != nil {
			return total, err
		}
		if len(p) == 0 {
			return total, nil
		}
		offset = 0
	}
	return total, io.EOF
}
