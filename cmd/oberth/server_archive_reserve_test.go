package main

import (
	"syscall"
	"testing"

	"github.com/oberthci/oberth/internal/logcontract"
)

func TestArchiveTransferReservesStateAndInodes(t *testing.T) {
	stat := syscall.Statfs_t{Bsize: 4096, Bavail: logcontract.ArchiveTransferReserve / 4096, Files: 100, Ffree: 1}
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

func TestArchiveTransferWithoutInodeCounts(t *testing.T) {
	stat := syscall.Statfs_t{Bsize: 4096, Bavail: logcontract.ArchiveTransferReserve / 4096}
	if !archiveReserveFits(stat) {
		t.Fatal("uncounted inodes refused a sufficient byte reserve")
	}
	stat.Bavail--
	if archiveReserveFits(stat) {
		t.Fatal("uncounted inodes bypassed the byte reserve")
	}
	stat.Bavail++
	stat.Files = 100
	if archiveReserveFits(stat) {
		t.Fatal("counted exhausted inodes were admitted")
	}
}
