package installer

import (
	"fmt"
	"github.com/oberthci/oberth/internal/stateport"
)

func (o UpgradeOptions) validateBackupLimit() error {
	if o.MaxDatabaseBytes == nil {
		return nil
	}
	_, err := (stateport.Options{MaxBytes: *o.MaxDatabaseBytes}).Limit()
	return err
}

func (o UpgradeOptions) backupOptions(options stateport.Options) stateport.Options {
	if o.MaxDatabaseBytes != nil {
		options.MaxBytes = *o.MaxDatabaseBytes
		// An unspecified producer bound belongs to the server. Verification accepts
		// its configured bound, including when retrying an older pending record.
		if options.MaxBytes == 0 {
			options.MaxBytes = stateport.HardMaxBytes
		}
	}
	return options
}

func (o UpgradeOptions) backupLimitReview() []string {
	if o.MaxDatabaseBytes == nil {
		return nil
	}
	bound := "server configuration"
	if *o.MaxDatabaseBytes != 0 {
		bound = fmt.Sprintf("%d bytes", *o.MaxDatabaseBytes)
	}
	return []string{"Backup database limit: " + bound}
}
