package installer

import "fmt"

func schemaRecoveryReview(r Record) []string {
	if r.Options.Schema == r.TargetSchema {
		return nil
	}
	archive := r.BackupPath
	if archive == "" {
		archive = "none requested; a pre-upgrade storage copy is required"
	}
	return []string{
		"Rollback cannot apply this schema transition; a pre-upgrade restore is required.",
		fmt.Sprintf("%s cannot open schema %d; use its matching signed schema-%d release to recover.", r.Source.Version, r.TargetSchema, r.Options.Schema),
		fmt.Sprintf("Pre-upgrade schema-%d database-only archive: %s", r.Options.Schema, archive),
		"Alternatively use the operator's pre-upgrade data-volume copy with that same release.",
		"Recovery destination: a separate empty data volume for the original installation; stop all writers first.",
		"Preserve the schema-upgraded volume. Recovery loses all history after the backup, including runs and receipts.",
		"The database-only archive excludes installation Secrets, store data and logs; it cannot perform a fresh-installation restore.",
	}
}
