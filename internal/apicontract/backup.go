package apicontract

// DatabaseBackupArgs optionally overrides the installation's backup bound.
// Zero keeps the configured bound; all callers share the 4 GiB hard maximum.
type DatabaseBackupArgs struct {
	WithHistory      bool  `json:"with_history,omitempty" desc:"Include run history in the backup."`
	MaxDatabaseBytes int64 `json:"max_database_bytes,omitempty" min:"0" max:"4294967296" desc:"Logical database byte limit; zero uses server configuration."`
}

// BackupSnapshotAudience belongs only to the native database snapshot endpoint.
const BackupSnapshotAudience = "oberth-backup"
