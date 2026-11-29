package main

import (
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestArchiveTransferReservesStateAndInodes(t *testing.T) {
	stat := syscall.Statfs_t{Bsize: 4096, Bavail: logcontract.ArchiveTransferReserve / 4096, Ffree: 1}
	if !archiveReserveFits(stat) {
		t.Fatal("measured reserve refused")
	}
	stat.Bavail--
	if archiveReserveFits(stat) {
		t.Fatal("insufficient transfer reserve admitted")
	}
	stat.Bavail++
	stat.Ffree = 0
	if archiveReserveFits(stat) {
		t.Fatal("exhausted state inodes admitted")
	}
}
