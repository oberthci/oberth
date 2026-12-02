package runlog

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLiveSnapshotUsesRetainedFilters(t *testing.T) {
	raw := []byte("vet started\nfile.go: bad format\nnext\nlast\n")
	for _, filter := range []Filter{{}, {Pattern: "bad", Context: 1}, {Tail: true, Limit: 2}, {Offset: 1, Limit: 1}, {ByteOffset: new(int64(12))}} {
		want, expected, err := scan(t.Context(), bytes.NewReader(raw), []span{{0, int64(len(raw))}}, filter)
		if err != nil {
			t.Fatal(err)
		}
		body, meta, err := ReadLive(t.Context(), bytes.NewReader(raw), filter)
		if err != nil || !bytes.Equal(body, want) || meta.ReturnedLines != expected.ReturnedLines || !meta.LivePreview || meta.HasMore || meta.NextByteOffset != 0 || len(meta.LineOffsets) != 0 || meta.Bytes != int64(len(raw)) || !meta.Follow {
			t.Fatal("live filter differs from retained filter", filter, string(body), meta, err)
		}
	}
}

func TestLiveSnapshotBoundsReadsAndWithholdsIncompleteRecord(t *testing.T) {
	raw := strings.Repeat("vet error\n", int(MaxScanBytes)/10+2)
	source := strings.NewReader(raw)
	body, meta, err := ReadLive(t.Context(), source, Filter{Tail: true, Limit: 2})
	if err != nil || int64(len(raw)-source.Len()) != MaxScanBytes || meta.ScannedBytes != MaxScanBytes || !meta.Truncated || meta.BytesExact || meta.ScanComplete || meta.TotalLines != 0 || meta.MatchedLines != 0 || len(meta.LineNumbers) != 0 || string(body) != "vet error\nvet error\n" {
		t.Fatal("live snapshot exceeded its bound or claimed exact totals", len(body), meta, err)
	}
}

func TestLiveSnapshotRefusesBeforeReadAndKeepsSourceErrors(t *testing.T) {
	for _, filter := range []Filter{{Pattern: "["}, {Offset: -1}, {Context: 51}, {ByteOffset: new(int64(-1))}} {
		if _, _, err := ReadLive(t.Context(), unreadLiveSource{t}, filter); err == nil {
			t.Fatal("invalid filter accepted", filter)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := ReadLive(ctx, unreadLiveSource{t}, Filter{}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled read accepted", err)
	}
	if _, _, err := ReadLive(t.Context(), &brokenSource{}, Filter{}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("source failure was hidden", err)
	}
}

type unreadLiveSource struct{ t *testing.T }

func (s unreadLiveSource) Read([]byte) (int, error) {
	s.t.Fatal("invalid or cancelled live read reached the source")
	return 0, io.EOF
}
