package installer

import "github.com/oberthci/oberth/internal/stateport"

func (o UpgradeOptions) validateBackupLimit() error {
	if o.MaxDatabaseBytes == nil {
		return nil
	}
	_, err := (stateport.Options{MaxBytes: *o.MaxDatabaseBytes}).Limit()
	return err
}

func (o UpgradeOptions) backupOptions(options stateport.Options) stateport.Options {
	options.WithHistory = o.WithHistory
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
