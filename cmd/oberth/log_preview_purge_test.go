package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestLogPreviewPhysicalCountsAcrossPurge(t *testing.T) {
	f := newPurgeComposition(t, false, false, false)
	c := testComposition(t)
	c.config.DatabaseFile, c.store, c.logs = f.db.path, f.db.Store, f.logs
	a := serverAdministration{&serverOwners{c: c}}

	before := checkedLogStoragePreview(t, a)
	if before.Body.Logical == 0 || before.Index.Logical == 0 {
		t.Fatal("fixture has no physical log evidence")
	}
	f.transfer(t)
	pending := checkedLogStoragePreview(t, a)
	if pending.Body != before.Body || pending.Index != before.Index {
		t.Fatal("intent subtracted bytes before physical removal", before, pending)
	}
	for range 2 {
		f.finish(t)
		after := checkedLogStoragePreview(t, a)
		if after.Body != (logcontract.StorageBytes{}) || after.Index != (logcontract.StorageBytes{}) || after.Unclassified != (logcontract.StorageBytes{}) {
			t.Fatal("completed purge retained or double-counted bytes", after)
		}
	}
}

func checkedLogStoragePreview(t *testing.T, a serverAdministration) logcontract.StoragePreview {
	t.Helper()
	p, err := a.logStoragePreview(t.Context())
	archiveTestOK(t, err)
	if !p.Complete || p.Protected.Logical != 0 || p.Unclassified.Logical != p.Body.Logical+p.Index.Logical || p.Unclassified.Allocated != p.Body.Allocated+p.Index.Allocated || p.ReclaimableBytes != nil {
		t.Fatal("purge preview lost exact accounting or promised reclamation", p)
	}
	return p
}
