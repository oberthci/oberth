package runlog

import (
	"bytes"
	"context"
	"io"
)

// ReadLive filters a bounded native snapshot without retaining it. At the byte
// bound, totals are unknown and the final record is withheld if unfinished.
// The caller owns source authorization, cancellation and closure.
func ReadLive(ctx context.Context, source io.Reader, filter Filter) ([]byte, Meta, error) {
	return readLive(ctx, source, filter, false)
}

// ReadLiveFailureTail adds earlier failure hints to a failed/held step preview.
// It retains ReadLive's bounded native snapshot and never creates stored cursors.
func ReadLiveFailureTail(ctx context.Context, source io.Reader, filter Filter) ([]byte, Meta, error) {
	return readLive(ctx, source, filter, true)
}

func readLive(ctx context.Context, source io.Reader, filter Filter, earlier bool) ([]byte, Meta, error) {
	if _, err := pattern(filter); err != nil {
		return nil, Meta{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, Meta{}, err
	}
	data, err := io.ReadAll(io.LimitReader(source, MaxScanBytes))
	if err != nil {
		return nil, Meta{}, err
	}
	bounded := int64(len(data)) == MaxScanBytes
	size := len(data)
	if bounded {
		if at := bytes.LastIndexByte(data, '\n'); at >= 0 {
			data = data[:at+1]
		} else {
			data = nil
		}
	}
	body, meta, err := scan(ctx, bytes.NewReader(data), []span{{0, int64(len(data))}}, filter)
	if err == nil && earlier {
		err = addEarlierFailures(ctx, failureSource{ReaderAt: bytes.NewReader(data), spans: []span{{0, int64(len(data))}}}, body, &meta)
	}
	meta.Follow, meta.Reason = true, liveReason
	meta.LivePreview, meta.HasMore, meta.NextByteOffset = true, false, 0
	meta.LineOffsets = nil
	meta.ScannedBytes = int64(size)
	meta.ScanLimitBytes = MaxScanBytes
	if bounded {
		meta.Reason = "native snapshot read limit reached"
		meta.Bytes, meta.BytesExact, meta.ScanComplete = int64(size), false, false
		meta.TotalLines, meta.MatchedLines, meta.LineNumbers = 0, 0, nil
		meta.Truncated = true
		if meta.Detail != "" {
			meta.Detail += "\n"
		}
		meta.Detail += "Native snapshot reached the 4 MiB read limit; this is a prefix and later output may be missing. To read later output, follow the live container stream."
		if missing := int64(size - len(data)); missing > 0 {
			meta.WithheldBytes += missing
			meta.WithheldLines++
		}
	}
	return body, meta, err
}
