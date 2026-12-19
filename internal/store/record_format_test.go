package store

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Each decode family answers an old-format record with the record-format
// reason naming its kind, never with the integrity answer.
func TestOldFormatRecordsNameTheirKind(t *testing.T) {
	t.Parallel()
	const run, issue, digest = "migration-run", 93, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, family := range []struct {
		record storedRecord
		change []string
		read   func(*testing.T, *Store) error
	}{
		{runRecord, []string{`UPDATE runs SET summary=json_set(summary,'$.created_at',7) WHERE id='migration-run'`}, func(t *testing.T, s *Store) error {
			_, err := s.Run(t.Context(), run)
			return err
		}},
		{stepsRecord, []string{`INSERT INTO native_steps VALUES('migration-run','{}')`}, func(t *testing.T, s *Store) error {
			_, err := s.Steps(t.Context(), run)
			return err
		}},
		{nodeRecord, []string{`INSERT INTO nodes VALUES('migration-run','build','build',0,'7',0)`}, func(t *testing.T, s *Store) error {
			_, err := s.Nodes(t.Context(), run)
			return err
		}},
		{timingRecord, []string{`INSERT INTO native_timing VALUES('migration-run','workflow','','7')`}, func(t *testing.T, s *Store) error {
			_, err := s.WorkflowTiming(t.Context(), run)
			return err
		}},
		{cycleRecord, []string{`UPDATE assist_cycles SET patch_files='[7]' WHERE run_id='migration-run' AND seq=2`}, func(t *testing.T, s *Store) error {
			q := stateport.HoldAction{RunID: run, Cycle: &stateport.AssistCycleChange{}}
			requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT node_id,pod_uid,hold_generation FROM assist_cycles WHERE run_id=? AND seq=2`, run).Scan(&q.NodeID, &q.PodUID, &q.Cycle.Generation))
			_, err := s.AssistCycle(t.Context(), q)
			return err
		}},
		{auditRecord, []string{`DROP TRIGGER audit_immutable`, `UPDATE audit SET details='{"sources":[{"export":{}}]}' WHERE id=1`}, func(t *testing.T, s *Store) error {
			_, _, err := s.Audit(t.Context(), 0, 100)
			return err
		}},
		{eventRecord, []string{`INSERT INTO events(repo,kind,dedupe,at,value) VALUES('origin/team/repo','run.held','old-format','2026-11-16T12:00:00Z','7')`}, func(t *testing.T, s *Store) error {
			_, err := s.Events(t.Context(), stateport.EventFilter{Limit: 10})
			return err
		}},
		{issueRecord, []string{`UPDATE issues SET value=json_set(value,'$.title',7) WHERE id=93`}, func(t *testing.T, s *Store) error {
			_, err := s.Issue(t.Context(), issue)
			return err
		}},
		{leaseRecord, []string{`INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(93,'7',0,0)`}, func(t *testing.T, s *Store) error {
			_, err := s.Issue(t.Context(), issue)
			return err
		}},
		{promotionRecord, []string{`INSERT INTO promotions(id,repo_id,run_id,revision,status,caller,value) VALUES('old-promotion',1,'migration-run',1,'passed','{}','7')`}, func(t *testing.T, s *Store) error {
			_, err := s.Promotion(t.Context(), "old-promotion")
			return err
		}},
		{publicationRecord, []string{`INSERT INTO publications(id,repo_id,run_id,status,value) VALUES('old-publication',1,'migration-run','delivered','7')`}, func(t *testing.T, s *Store) error {
			_, err := s.Publications(t.Context(), stateport.RecordFilter{Limit: 10})
			return err
		}},
		{receiveRecord, []string{`UPDATE receives SET binding=CAST('7' AS BLOB) WHERE id='receive-migration-run'`}, func(t *testing.T, s *Store) error {
			_, err := s.ReceiveClaims(t.Context(), "receive-migration-run")
			return err
		}},
		{receiveHeadRecord, []string{`INSERT INTO receive_heads VALUES(1,'refs/heads/old','` + strings.Repeat("b", 40) + `',CAST('{}' AS BLOB),0)`}, func(t *testing.T, s *Store) error {
			_, err := s.ReceivedHeads(t.Context(), stateport.ReceivedRef{Repo: "origin/team/repo", Ref: "refs/heads/old", ObjectSHA: strings.Repeat("b", 40)})
			return err
		}},
		{admissionRecord, []string{`UPDATE runs SET admission=CAST('{"workflow":{}}' AS BLOB) WHERE id='migration-run'`}, func(t *testing.T, s *Store) error {
			_, err := s.Run(t.Context(), run)
			return err
		}},
		{scheduleAdmissionRecord, []string{`INSERT INTO schedule_admissions(repo_id,entry,digest,value) VALUES(1,'nightly','` + digest + `',CAST('7' AS BLOB))`}, func(t *testing.T, s *Store) error {
			_, err := s.ScheduleAdmission(t.Context(), 1, "nightly", digest)
			return err
		}},
		{protocolRecord, []string{`DROP TRIGGER protocol_immutable`, `UPDATE protocol SET identity=''`}, func(t *testing.T, s *Store) error {
			_, _, err := s.StateMetadata(t.Context())
			return err
		}},
		{childProofRecord, []string{`INSERT INTO child_proofs VALUES('migration-run','7')`}, func(t *testing.T, s *Store) error {
			_, err := s.ChildProof(t.Context(), run)
			return err
		}},
		{invitationRecord, []string{`INSERT INTO invitations(id,digest,value) VALUES('old-invitation','` + digest + `','7')`}, func(t *testing.T, s *Store) error {
			_, err := s.ReserveInvitation(t.Context(), stateport.InvitationReservation{ID: "old-invitation", Digest: digest, Token: "token", Until: testOptions().Clock().Add(time.Hour)})
			return err
		}},
		{grantRecord, []string{`UPDATE authority_grants SET value='7'`}, func(t *testing.T, s *Store) error {
			_, err := s.Grants(t.Context(), nil)
			return err
		}},
		{keyRecord, []string{`UPDATE keys SET scope='{}' WHERE fingerprint='SHA256:fixture-lane'`}, func(t *testing.T, s *Store) error {
			_, err := s.Key(t.Context(), "SHA256:fixture-lane")
			return err
		}},
	} {
		t.Run(string(family.record), func(t *testing.T) {
			t.Parallel()
			path, _ := migrationFixturePath(t, 28)
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			defer s.Close()
			for _, change := range family.change {
				_, err = s.writer.ExecContext(t.Context(), change)
				requireOK(t, err)
			}
			requireRecordFormat(t, family.read(t, s), family.record)
		})
	}
}

// A schedule admission whose body names another repository than its row
// is read as a record this release cannot decode.
func TestScheduleAdmissionIdentityIsRecordFormat(t *testing.T) {
	t.Parallel()
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	path, _ := migrationFixturePath(t, 28)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer s.Close()
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO schedule_admissions(repo_id,entry,digest,value) VALUES(1,'nightly',?,CAST(? AS BLOB))`,
		digest, `{"digest":"`+digest+`","repo":"origin/team/other","schedule_entry":"nightly"}`)
	requireOK(t, err)
	_, err = s.ScheduleAdmission(t.Context(), 1, "nightly", digest)
	requireRecordFormat(t, err, scheduleAdmissionRecord)
}

func requireRecordFormat(t *testing.T, err error, record storedRecord) {
	t.Helper()
	if err == nil {
		t.Fatal("old-format record was accepted")
	}
	p := publicerr.Classify(err)
	_, _, remedy := message(recordFormat)
	if p.Code() != publicerr.SchemaRefused || p.Reason() != string(record)+" record cannot be decoded." || p.Remedy() != remedy {
		t.Fatal("old-format record lost its record-format answer", p)
	}
}

// A restore seam that keeps its digest but cannot be decoded is an old-format
// audit record; a seam whose digest no longer matches is chain damage.
func TestRestoreSeamFormatIsNotChainDamage(t *testing.T) {
	t.Parallel()
	const previous = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, details string
		tampered      bool
		record        storedRecord
	}{
		{"details", `7`, false, auditRecord},
		{"time", `{"old_chain":{"head":{"id":4,"sha256":"` + previous + `"},"time":"16 Nov 2026"}}`, false, auditRecord},
		{"end", `{"old_chain":{"head":{"id":-4,"sha256":"` + previous + `"},"time":"2026-11-16T11:00:00Z"}}`, false, auditRecord},
		{"digest", `{"old_chain":{"head":{"id":4,"sha256":"` + previous + `"},"time":"2026-11-16T11:00:00Z"}}`, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := testStore(t)
			domain := s.options.Protocol.AuditDomain
			seam := model.AuditAction{ID: 1, Actor: "restore", Action: restoreSeamAction, ResourceType: "installation", Details: tc.details, CreatedAt: at}
			hash := stateport.AuditDigest(domain, previous, seam)
			if tc.tampered {
				hash = stateport.AuditDigest(domain, previous, model.AuditAction{ID: 1, Actor: "someone else"})
			}
			for _, change := range []string{`DROP TRIGGER audit_retained`, `DELETE FROM audit`} {
				_, err := s.writer.ExecContext(t.Context(), change)
				requireOK(t, err)
			}
			_, err := s.writer.ExecContext(t.Context(), `INSERT INTO audit VALUES(?,?,?,?,?,?,?,?,?)`, seam.ID, seam.Actor, seam.Action, seam.ResourceType, seam.ResourceID, seam.Details, seam.CreatedAt.Format(timestampFormat), previous, hash)
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `UPDATE audit_head SET id=1,hash=? WHERE singleton=1`, hash)
			requireOK(t, err)
			_, _, listed := s.Audit(t.Context(), 0, 100)
			tx, err := s.auditReaders.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			requireOK(t, err)
			_, verified := verifyAudit(t.Context(), tx, domain)
			requireOK(t, tx.Rollback())
			for _, err := range []error{listed, verified} {
				if tc.record != "" {
					requireRecordFormat(t, err, tc.record)
				} else if p := publicerr.Classify(err); p.Code() != publicerr.SchemaRefused || p.Reason() != "database integrity verification failed" {
					t.Fatal("tampered seam lost its integrity answer", p)
				}
			}
		})
	}
}
