package main

import (
	"path/filepath"
	"syscall"

	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

const (
	archiveReserveReason = "archive transfer needs free state"
	archiveReserveRemedy = "Free state storage and retry; keep the archive until its receipt is safely transferred."
)

func archiveTransferHeadroom(database string) error {
	var stat syscall.Statfs_t
	err := syscall.Statfs(filepath.Dir(database), &stat)
	if err != nil || !archiveReserveFits(stat) {
		return publicerr.New(publicerr.Unavailable, archiveReserveReason, archiveReserveRemedy, err)
	}
	return nil
}

func archiveReserveFits(stat syscall.Statfs_t) bool {
	if stat.Bsize <= 0 || (stat.Files != 0 && stat.Ffree == 0) {
		return false
	}
	blocks := (uint64(logcontract.ArchiveTransferReserve) + uint64(stat.Bsize) - 1) / uint64(stat.Bsize)
	return stat.Bavail >= blocks
}
