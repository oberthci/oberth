package store

import (
	"database/sql"
	"errors"
	"fmt"
	"syscall"

	"github.com/oberthci/oberth/internal/publicerr"
	"modernc.org/sqlite"
)

type refusal int

const (
	invalid refusal = iota
	missing
	conflict
	unavailable
	schema
	migrationGap
	olderSchema
	foreignProtocol
	newerSchema
	forbidden
	corrupt
	recordFormat
	ambiguous
	transition
	space
	tooLarge
	locked
	diskFull
	readOnlyVolume
	damagedArchive
	unsupportedArchive
	stageBusy
	exists
	staleRevision
	terminalRun
	pendingPublication
	bindingChanged
	assistNotRequested
	purgeProtected
	logBodyTrimmed
	purgeRunning
	purgeReceiptChanged
	purgeReconciliation
	incompleteEvidence
	assistedEvidence
	attemptChanged
	publicationSettled
	lockHeld
	issueChanged
	nodeBinding
	nodeRegression
	nodeRetention
	eventDedupe
	repositoryBound
	repositoryBusy
	upstreamBound
	upstreamChanged
	foreignOrganization
	claimBound
	invitationHeld
	invitationExpired
	lastAdmin
	receiveChanged
	noAdmission
	attemptInFlight
	retryDeferred
	workflowBound
	unboundReason
	invalidTrigger
	invalidGlob
	invalidCommit
	ambiguousCommit
	scheduleAdmissionExpired
	observationIdentity
	observationRetention
	unknownBackupTable
)

func refuse(kind refusal, cause error) error {
	code, reason, remedy := message(kind)
	problem := publicerr.New(code, reason, remedy, cause)
	if kind == lockHeld {
		problem.Detail = "Next: issue_get with this issue ID to read its lock expiry; after expiry, call issue_lock before editing."
	}
	return problem
}

type diagnostic struct {
	code           publicerr.Code
	reason, remedy string
}

func message(kind refusal) (publicerr.Code, string, string) {
	d, ok := diagnostics()[kind]
	if !ok {
		panic("unknown state refusal")
	}
	return d.code, d.reason, d.remedy
}

func databaseError(err error) error {
	if err == nil {
		return nil
	}
	var public *publicerr.Error
	if errors.As(err, &public) {
		return err
	}
	if errors.Is(err, sql.ErrNoRows) {
		return refuse(missing, err)
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return refuse(diskFull, err)
	}
	if errors.Is(err, syscall.EROFS) {
		return refuse(readOnlyVolume, err)
	}
	var database *sqlite.Error
	if errors.As(err, &database) {
		return refuse(sqliteRefusal(database.Code()), err)
	}
	return refuse(unavailable, err)
}

func sqliteRefusal(code int) refusal {
	switch code & 255 {
	case 5:
		return locked
	case 8:
		return readOnlyVolume
	case 13:
		return diskFull
	case 19:
		return invalid
	case 11, 26:
		return corrupt
	default:
		return unavailable
	}
}

// requiredRow answers a read of a row that the audit chain or a digest
// reference needs. Its absence is damage; other query errors keep their
// database answer, such as unavailable for a busy or cancelled read.
func requiredRow(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return refuse(corrupt, err)
	}
	return databaseError(err)
}

// storedRecord names a family of stored records in the record-format answer.
type storedRecord string

const (
	runRecord               storedRecord = "Run"
	stepsRecord             storedRecord = "Run steps"
	nodeRecord              storedRecord = "Node"
	timingRecord            storedRecord = "Timing"
	cycleRecord             storedRecord = "Assist cycle"
	auditRecord             storedRecord = "Audit"
	eventRecord             storedRecord = "Event"
	issueRecord             storedRecord = "Issue"
	leaseRecord             storedRecord = "Issue lease"
	promotionRecord         storedRecord = "Promotion"
	publicationRecord       storedRecord = "Publication"
	receiveRecord           storedRecord = "Receive"
	receiveHeadRecord       storedRecord = "Receive head"
	admissionRecord         storedRecord = "Admission"
	scheduleAdmissionRecord storedRecord = "Schedule admission"
	childProofRecord        storedRecord = "Child proof"
	invitationRecord        storedRecord = "Invitation"
	grantRecord             storedRecord = "Grant"
	keyRecord               storedRecord = "Key"
	protocolRecord          storedRecord = "Protocol"
	archiveRecord           storedRecord = "Log archive"
	credentialRecord        storedRecord = "Credential"
	sessionRecord           storedRecord = "Issue session"
	observationRecord       storedRecord = "Observation"
)

// undecodable answers a stored record this release cannot read, such as one
// in an older format. It builds every record-format answer. Integrity
// answers stay with real database damage.
func undecodable(record storedRecord, cause error) *publicerr.Error {
	code, reason, remedy := message(recordFormat)
	return publicerr.New(code, fmt.Sprintf(reason, record), remedy, cause)
}

// recordField scans a required JSON projection. SQLite returns NULL for a
// missing field. Only conversion failures belong to the record, so leave
// query and iteration errors to databaseError.
type recordField[T any] struct {
	record storedRecord
	target *T
}

func (f recordField[T]) Scan(value any) error {
	var field sql.Null[T]
	if err := field.Scan(value); err != nil || !field.Valid {
		return undecodable(f.record, err)
	}
	*f.target = field.V
	return nil
}

func measuredRefusal(kind refusal, detail string) error {
	code, reason, remedy := message(kind)
	err := publicerr.New(code, reason, remedy, nil)
	err.Detail = detail
	return err
}
