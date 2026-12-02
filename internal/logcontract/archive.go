package logcontract

import (
	"context"
	"encoding/json"
	"time"
)

const (
	ArchiveVersion                = 1
	MaxInfrastructureRecords      = 2048
	MaxInfrastructureBytes        = 1 << 20
	MaxArchiveMetadataBytes       = 2 << 10
	ArchiveTransferReserve        = 8 << 20
	archiveRemovalMetadataReserve = 768
)

// ArchiveFile identifies the original owned name, including its physical charge.
type ArchiveFile struct {
	Present            bool `json:"present"`
	Device, Inode      uint64
	Logical, Allocated int64
}

// ArchiveProof binds a native collection handoff to one durable log generation.
type ArchiveProof struct {
	Version     int
	Generation  int64
	WorkflowUID string
	Digest      string
	Empty       bool
	Body, Index ArchiveFile
}

type ArchiveSnapshot struct {
	Proof          ArchiveProof
	Infrastructure json.RawMessage
}

// ArchiveRemoval is bounded progress for one attempt, not reclaimed capacity.
// The immutable proof always retains the original logical and allocated totals.
// Its zero value means no removal work ran and supplies no progress to record.
type ArchiveRemoval struct {
	BodyRemaining, IndexRemaining bool
	DirectorySynced               bool
	RemainingKnown                bool
	RemovedLogical                int64
	Reason                        string
}

// ArchiveState is read through C7 before admission and after ownership transfer.
type ArchiveState struct {
	Generation           int64
	Handoff              *ArchiveProof
	Snapshot             *ArchiveSnapshot
	Removal              *ArchiveRemoval
	Receipt              string
	Completed            bool
	CompletionUnknown    bool
	BegunAt, CompletedAt time.Time
}

// ArchiveOwner never calls logs. C8 invokes these methods outside its root gate.
type ArchiveOwner interface {
	ReopenArchive(context.Context, string) (int64, error)
	ArchiveState(context.Context, string) (ArchiveState, error)
	CommitArchive(context.Context, string, ArchiveProof) error
	MarkArchiveUnknown(context.Context, string) error
	BeginArchiveTrim(context.Context, string) (*ArchiveProof, error)
}

// PurgeMetadataFits reserves space for bounded removal facts, timestamps and
// protocol fields in addition to the original proof and receipt identities.
func (p ArchiveProof) PurgeMetadataFits(id, receipt string) bool {
	metadata := struct {
		Proof          ArchiveProof
		RunID, Receipt string
	}{p, id, receipt}
	data, err := json.Marshal(metadata)
	return err == nil && len(data)+archiveRemovalMetadataReserve <= MaxArchiveMetadataBytes
}
