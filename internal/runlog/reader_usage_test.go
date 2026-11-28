package runlog

import (
	"io"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestLogUsageBudgetOpenReaders(t *testing.T) {
	s := newStore(t, 4096)
	capture(t, s, native("one"), "retained output\n")
	first := openUsageStream(t, s)
	defer func() { _ = first.Close() }()
	second := openUsageStream(t, s)
	defer func() { _ = second.Close() }()
	before := inventoryUsage(t, s)
	checkReaderCharge(t, before, readerCharge{descriptors: 2})
	if err := s.root.Remove("run.log"); err != nil {
		t.Fatal(err)
	}
	after := inventoryUsage(t, s)
	checkReaderCharge(t, after, readerCharge{bytes: before.Body, descriptors: 2, inodes: 1})
	if after.Body != (logcontract.StorageBytes{}) {
		t.Fatal("unlinked body remains in directory accounting", after)
	}
	body, err := io.ReadAll(first)
	if err != nil || string(body) != "retained output\n" {
		t.Fatal("open snapshot lost its bytes", string(body), err)
	}
	for range 2 {
		if err := first.Close(); err != nil {
			t.Fatal(err)
		}
	}
	remaining := inventoryUsage(t, s)
	checkReaderCharge(t, remaining, readerCharge{bytes: before.Body, descriptors: 1, inodes: 1})
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	closed := inventoryUsage(t, s)
	checkReaderCharge(t, closed, readerCharge{})
	if after.AllocatedBytes != after.Index.Allocated+after.Directory.Allocated+before.Body.Allocated {
		t.Fatal("open-reader allocation omitted from the total", after)
	}
}

func openUsageStream(t *testing.T, s *Store) io.ReadCloser {
	t.Helper()
	r, err := s.OpenStream(t.Context(), "run", ReadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func inventoryUsage(t *testing.T, s *Store) logcontract.StoragePreview {
	t.Helper()
	out, err := s.Inventory(t.Context(), usageClock)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type readerCharge struct {
	bytes               logcontract.StorageBytes
	descriptors, inodes int
}

func checkReaderCharge(t *testing.T, out logcontract.StoragePreview, want readerCharge) {
	t.Helper()
	if out.OpenReaders != want.bytes || out.OpenReaderCount != want.descriptors || out.OpenReaderFiles != want.inodes {
		t.Fatal("open reader allocation or lifetime differs", out, want)
	}
}

func TestLogUsageReadersReleaseOnReadAndFailure(t *testing.T) {
	s := newStore(t, 4096)
	capture(t, s, native("one"), "retained output\n")
	if _, _, err := s.Read(t.Context(), "run", ReadRequest{}); err != nil {
		t.Fatal(err)
	}
	stream, err := s.OpenStream(t.Context(), "run", ReadRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// An externally closed descriptor makes accounting unknown, never free.
	if err := stream.(*storedStream).file.Close(); err != nil {
		t.Fatal(err)
	}
	unknown, err := s.Inventory(t.Context(), usageClock)
	if err != nil || unknown.Complete || unknown.BudgetHeadroomBytes != nil || unknown.OpenReaderCount != 1 {
		t.Fatal("uninspectable reader granted headroom", unknown, err)
	}
	if err := stream.Close(); err == nil {
		t.Fatal("closed descriptor did not report close failure")
	}
	closed, err := s.Inventory(t.Context(), usageClock)
	if err != nil || !closed.Complete || closed.OpenReaderCount != 0 {
		t.Fatal("read or close leaked its tracking", closed, err)
	}
}
