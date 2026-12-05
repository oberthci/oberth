package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"time"
)

type InvitationReservation struct {
	ID, Digest, Token string
	Until             time.Time
	Events            []EventWrite
}

type Invitation struct {
	Public model.Invitation
	Digest string
}

type Enrollment struct {
	Reservation                string
	Events                     []EventWrite
	InvitationID, Digest, SPKI string
	Key                        Key
	Credential                 Credential
}

type IssueLockRequest struct {
	ID      int64
	Owner   string
	Display model.IssueLockDisplay
}

type IssueClose struct {
	ID, Revision int64
	WorkID       string
}

type Key struct {
	Fingerprint, Identity, Kind string
	Admin, ParkOnPush, Revoked  bool
	Scope                       []string
	RevokedAt                   *time.Time
	ExpiresAt                   time.Time
}

type Credential struct {
	Digest, Fingerprint string
	ExpiresAt           time.Time
}

// IssueScope grants upstreams or exact repository issues. Upstream-wide tasks
// require an upstream grant; Global includes installation tasks.
type IssueScope struct {
	Upstreams []string
	Global    bool
}

// IssuePage is one page of a scope's issues, newest first, read in one
// snapshot with its totals. Counts covers every visible issue matching the
// filter's repository, kind and query; Total those matching the whole
// filter; Offset those of Total newer than the page's newest issue, or than
// its cursor when the page is empty.
type IssuePage struct {
	DeliveryIncomplete bool
	Finished           *model.IssueFinished
	Workspace          *model.IssueWorkspace
	Issues             []model.Issue
	Counts             model.IssueCounts
	Total              int
	Offset             int
}

// CertificateBinding renews the uplink lifetime with its public certificate pin.
type CertificateBinding struct {
	Fingerprint, SPKI string
	ExpiresAt         time.Time
}
