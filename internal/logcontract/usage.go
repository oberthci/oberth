package logcontract

import "time"

const (
	DefaultRetentionBudgetBytes int64 = 2 << 30
	// DatabaseReserveBytes includes state, evidence indexes and future timing receipts.
	DatabaseReserveBytes int64 = 2 << 30
	// WorkingReserveBytes leaves fixed headroom for spools, mirrors and scratch.
	WorkingReserveBytes int64 = 2 << 30
)

// StorageBytes separates apparent file length from filesystem allocation.
type StorageBytes struct {
	Logical   int64 `json:"logical"`
	Allocated int64 `json:"allocated"`
}

// Usage describes one physical archive, independently of a selected log window.
// Eligibility stays unknown until the ordered purge owner supplies its fence.
type Usage struct {
	PhysicalRunID      string       `json:"physical_run_id"`
	SampledAt          time.Time    `json:"sampled_at"`
	Body               StorageBytes `json:"body"`
	Index              StorageBytes `json:"index"`
	CaptureLimitBytes  int64        `json:"capture_limit_bytes"`
	Trimmed            bool         `json:"trimmed"`
	CaptureLimited     bool         `json:"capture_limited"`
	CaptureReason      string       `json:"capture_reason,omitempty"`
	Incomplete         bool         `json:"incomplete"`
	AccountingComplete bool         `json:"accounting_complete"`
	PurgePending       bool         `json:"purge_pending"`
	PurgeCompleted     bool         `json:"purge_completed"`
	PurgeTime          *time.Time   `json:"purge_time"` // Legacy receipts have no completion timestamp.
	ProtectionReason   string       `json:"protection_reason"`
	EligibilityKnown   bool         `json:"eligibility_known"`
}

// StoragePreview is an advisory, non-atomic directory inventory. Unknown entries
// remain charged and make accounting incomplete. Protection is sampled once
// between StartedAt and FinishedAt, separately from file sizes. No field promises
// reclamation.
type StoragePreview struct {
	TrimsRefused         uint64        `json:"trims_refused"`
	PendingTrims         int           `json:"pending_trims"`
	Evictions            int64         `json:"evictions"`
	RetainedBytes        int64         `json:"retained_bytes"`
	State                *StateStorage `json:"state,omitempty"`
	Atomic               bool          `json:"atomic"`
	StartedAt            time.Time     `json:"started_at"`
	FinishedAt           time.Time     `json:"finished_at"`
	Complete             bool          `json:"complete"`
	Body                 StorageBytes  `json:"body"`
	Index                StorageBytes  `json:"index"`
	Staging              StorageBytes  `json:"staging"`
	Unknown              StorageBytes  `json:"unknown"`
	Directory            StorageBytes  `json:"directory"`
	Protected            StorageBytes  `json:"protected"`
	Unclassified         StorageBytes  `json:"unclassified"`
	OpenSpools           StorageBytes  `json:"open_spools"`
	OpenSpoolCount       int           `json:"open_spool_count"`
	OpenReaders          StorageBytes  `json:"open_readers"`
	OpenReaderCount      int           `json:"open_reader_count"`
	OpenReaderFiles      int           `json:"open_reader_files"`
	ActiveReservations   int           `json:"active_reservations"`
	UnknownEntries       int           `json:"unknown_entries"`
	NonregularEntries    int           `json:"nonregular_entries"`
	LogicalBytes         int64         `json:"logical_bytes"`
	AllocatedBytes       int64         `json:"allocated_bytes"`
	FreeBytes            uint64        `json:"free_bytes"`
	FreeInodes           uint64        `json:"free_inodes"`
	BudgetBytes          int64         `json:"budget_bytes"`
	BudgetHeadroomBytes  *int64        `json:"budget_headroom_bytes"`
	RequiredReserveBytes *int64        `json:"required_reserve_bytes"` // Includes unobserved queued children/drain growth; unknown here.
	ReclaimableBytes     *int64        `json:"reclaimable_bytes"`      // Requires the later ordered purge protocol.
}

// StateStorage accounts for retained state beside the log root. Missing files,
// nonregular entries or exhausted traversal bounds withhold state headroom.
type StateStorage struct {
	Complete            bool         `json:"complete"`
	Database            StorageBytes `json:"database"`
	WAL                 StorageBytes `json:"wal"`
	Git                 StorageBytes `json:"git"`
	Other               StorageBytes `json:"other"`
	LogicalBytes        int64        `json:"logical_bytes"`
	AllocatedBytes      int64        `json:"allocated_bytes"`
	UnknownEntries      int          `json:"unknown_entries"`
	BudgetBytes         int64        `json:"budget_bytes"`
	BudgetHeadroomBytes *int64       `json:"budget_headroom_bytes"`
}
