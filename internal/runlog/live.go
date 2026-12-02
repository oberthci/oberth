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
	meta.Follow, meta.Reason = true, liveReason
	meta.LivePreview, meta.HasMore, meta.NextByteOffset = true, false, 0
	meta.LineOffsets = nil
	meta.ScannedBytes = int64(size)
	if bounded {
		meta.Bytes, meta.BytesExact, meta.ScanComplete = int64(size), false, false
		meta.TotalLines, meta.MatchedLines, meta.LineNumbers = 0, 0, nil
		meta.Truncated = true
		meta.Detail = "Native snapshot reached the 4 MiB read limit; follow the live container stream for later output."
		if missing := int64(size - len(data)); missing > 0 {
			meta.WithheldBytes += missing
			meta.WithheldLines++
		}
	}
	return body, meta, err
}
