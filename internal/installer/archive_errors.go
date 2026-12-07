package installer

import (
	"errors"
	"os"
	"syscall"

	"github.com/oberthci/oberth/internal/publicerr"
)

func backupFailure(code string, err error, path string) error {
	if err == nil {
		return nil
	}
	if refusal := backupSourceRefusal(err); refusal != nil && (refusal.Code() == publicerr.Forbidden || refusal.Code() == publicerr.DatabaseTooLarge || refusal.ID == "backup-limit-unsupported") {
		return publicerr.Classify(err)
	}
	return described(code, err, path+"\n"+problemDetail(err, ""))
}

// backupSourceRefusal recognizes source failures whose truncated input cannot
// supply an independent inspection diagnosis. Access and size refusals also stay top-level.
func backupSourceRefusal(err error) *publicerr.Error {
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) {
		return nil
	}
	if refusal.Code() == publicerr.Forbidden || refusal.Code() == publicerr.DatabaseTooLarge || refusal.ID == "backup-limit-unsupported" {
		return refusal
	}
	switch refusal.ID {
	case "snapshot-lost", "snapshot-deadline":
		return refusal
	}
	return nil
}

func backupLinkFailure(err error, path string) error {
	code := "backup-publish"
	switch {
	case errors.Is(err, os.ErrExist):
		code = "restore-exists"
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.ENOTSUP), errors.Is(err, syscall.EOPNOTSUPP), errors.Is(err, syscall.EXDEV), errors.Is(err, syscall.ENOSYS):
		code = "backup-hardlink"
	}
	return backupFailure(code, err, path)
}

func backupDirectorySyncFailure(err error, path string) error {
	return backupFailure("backup-directory-sync", err, path)
}
