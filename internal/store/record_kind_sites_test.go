package store

import (
	"database/sql"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// readKindSite reads a store through one internal decode site.
type readKindSite func(*testing.T, *Store, *sql.Tx) error

// Each decode site answers a stored value it cannot read with the
// record-format answer naming the record's kind.
func TestDecodeSitesNameTheirRecordKind(t *testing.T) {
	t.Parallel()
	const run = "migration-run"
	far := testOptions().Clock().Add(240 * time.Hour).UTC().Format(timestampFormat)
	past := testOptions().Clock().Add(-time.Hour).UTC().Format(timestampFormat)
	observation := func(id, deadline string) string {
		return `INSERT INTO observations VALUES('` + id + `','owner','working','` + deadline + `','` + far + `',1,'{"Tool":"events_wait","Revision":"7"}')`
	}
	held := stateport.HoldAction{RunID: run, NodeID: "node", PodUID: "pod", Cycle: &stateport.AssistCycleChange{Generation: 1, NativeUID: "uid"}}
	for _, site := range []struct {
		name   string
		record storedRecord
		change []string
		read   readKindSite
	}{
		{"archive handoff", archiveRecord, []string{`UPDATE runs SET archive_handoff='7' WHERE id='` + run + `'`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.ArchiveState(t.Context(), run)
			return err
		}},
		{"archive snapshot", archiveRecord, []string{`UPDATE purge SET receipt='receipt',snapshot='7' WHERE run_id='` + run + `'`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.ArchiveState(t.Context(), run)
			return err
		}},
		{"archive handoff check", archiveRecord, []string{`UPDATE runs SET archive_handoff='{}' WHERE id='` + run + `'`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.ArchiveState(t.Context(), run)
			return err
		}},
		{"archive snapshot check", archiveRecord, []string{`UPDATE purge SET receipt='receipt',snapshot='{}' WHERE run_id='` + run + `'`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.ArchiveState(t.Context(), run)
			return err
		}},
		{"archive time", archiveRecord, []string{`UPDATE purge SET snapshot='',begun_at='16 Nov 2026' WHERE run_id='` + run + `'`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.ArchiveState(t.Context(), run)
			return err
		}},
		{"archive removal", archiveRecord, []string{`UPDATE purge SET receipt='receipt',snapshot='7' WHERE run_id='` + run + `'`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			_, _, err := loadArchivePurgeRecord(t.Context(), tx, run, "receipt")
			return err
		}},
		{"archive removal check", archiveRecord, []string{`UPDATE purge SET receipt='receipt',snapshot='{}' WHERE run_id='` + run + `'`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			_, _, err := loadArchivePurgeRecord(t.Context(), tx, run, "receipt")
			return err
		}},
		{"archive transfer", archiveRecord, []string{`UPDATE purge SET receipt='receipt',snapshot='7' WHERE run_id='` + run + `'`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			return transferredArchive(t.Context(), tx, ArchiveTransfer{RunID: run, Receipt: "receipt"})
		}},
		{"archive purge finish", archiveRecord, nil, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			return checkPurgeFinish(t.Context(), tx, run, "7")
		}},
		{"archive purge finish check", archiveRecord, nil, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			return checkPurgeFinish(t.Context(), tx, run, "{}")
		}},
		{"cycle start", cycleRecord, []string{`UPDATE assist_cycles SET started_at='16 Nov 2026' WHERE run_id='` + run + `' AND seq=2`}, readCycle(`seq=2`)},
		{"cycle finish", cycleRecord, []string{`DROP TRIGGER assist_cycle_terminal`, `UPDATE assist_cycles SET finished_at='16 Nov 2026' WHERE run_id='` + run + `' AND outcome!='open'`}, readCycle(`outcome!='open'`)},
		{"credential expiry", credentialRecord, nil, func(t *testing.T, s *Store, _ *sql.Tx) error {
			k := stateport.Key{Fingerprint: "SHA256:fixture-lane", Identity: "lane", Kind: "operator"}
			return s.validAuthentication(&k, `null`, "16 Nov 2026")
		}},
		{"key scope", keyRecord, nil, func(t *testing.T, s *Store, _ *sql.Tx) error {
			k := stateport.Key{Fingerprint: "SHA256:fixture-lane", Identity: "lane", Kind: "operator"}
			return s.validAuthentication(&k, `{}`, far)
		}},
		{"certificate key scope", keyRecord, []string{`INSERT INTO keys VALUES('SHA256:pinned','pinned',0,'{}','operator',0,0,NULL,NULL)`, `INSERT INTO pins VALUES('` + publicPin(t) + `','SHA256:pinned')`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.AuthenticateCertificate(t.Context(), 1, publicPin(t))
			return err
		}},
		{"other admin expiry", credentialRecord, []string{`UPDATE keys SET admin=0`, `INSERT INTO keys VALUES('SHA256:second-admin','second',1,'null','operator',0,0,NULL,NULL)`, `INSERT INTO credentials(digest,fingerprint,expires) VALUES('digest','SHA256:second-admin','16 Nov 2026')`}, func(t *testing.T, s *Store, tx *sql.Tx) error {
			_, err := s.hasOtherAdmin(t.Context(), tx, "SHA256:first-admin")
			return err
		}},
		{"last backup", auditRecord, []string{`DROP TRIGGER audit_immutable`, `UPDATE audit SET action='backup.completed',created_at='16 Nov 2026' WHERE id=(SELECT id FROM audit_head)`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			return s.loadLastBackup(t.Context())
		}},
		{"backup at head", auditRecord, []string{`DROP TRIGGER audit_immutable`, `UPDATE audit SET created_at='16 Nov 2026' WHERE id=(SELECT id FROM audit_head)`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			_, err := backupAtHead(t.Context(), tx)
			return err
		}},
		{"hold participant", auditRecord, []string{`INSERT INTO audit VALUES((SELECT max(id)+1000 FROM audit),'agent','run.assist','run','` + run + `','{"NodeID":"node","PodUID":"pod","Cycle":{"Generation":1,"NativeUID":"uid"},"Participant":7}','` + far + `','','')`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.HoldParticipants(t.Context(), held)
			return err
		}},
		{"active observation", observationRecord, []string{observation("active", far)}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.ActiveHoldObservations(t.Context(), s.options.Clock())
			return err
		}},
		{"observation", observationRecord, []string{observation("one", far)}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.Observation(t.Context(), "owner", "one")
			return err
		}},
		{"predecessor observation", observationRecord, []string{observation("one", far)}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.PredecessorObservation(t.Context(), "owner", "one")
			return err
		}},
		{"overdue observation", observationRecord, []string{observation("overdue", past)}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.OverdueObservations(t.Context(), "owner", s.options.Clock())
			return err
		}},
		{"observation expiry", observationRecord, []string{`INSERT INTO observations VALUES('expiry','owner','done','` + far + `','2099-01-01 later',1,'{}')`}, func(t *testing.T, s *Store, tx *sql.Tx) error {
			limit := 1
			s.options.RetainedObservationsPerIdentity = &limit
			return s.observationRoom(t.Context(), tx, stateport.ObservationRecord{Owner: "owner", Status: "done"})
		}},
		{"delivery receipt", publicationRecord, []string{`INSERT INTO publications(id,repo_id,run_id,status,value) VALUES('receipt',1,'` + run + `','delivered','{"promotion_id":"absent","created_at":"16 Nov 2026"}')`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			_, _, err := deliveryReceipts(t.Context(), tx, []string{"origin/team/repo"}, nil)
			return err
		}},
		{"release receipt", publicationRecord, []string{`INSERT INTO publications(id,repo_id,run_id,status,value) VALUES('receipt',1,'` + run + `','delivered','{"release":{"tag":"v9.9.9","commit_sha":"abc"},"created_at":"16 Nov 2026"}')`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			_, _, err := deliveryReceipts(t.Context(), tx, []string{"origin/team/repo"}, nil)
			return err
		}},
		{"lease run time", runRecord, []string{`UPDATE runs SET status='running',summary=json_set(summary,'$.created_at','16 Nov 2026') WHERE id='` + run + `'`}, readLeaseRun},
		{"lease run steps", stepsRecord, []string{`UPDATE runs SET status='running' WHERE id='` + run + `'`, `INSERT OR REPLACE INTO native_steps VALUES('` + run + `','{}')`}, readLeaseRun},
		{"issue session", sessionRecord, []string{`INSERT INTO issue_sessions VALUES('session','7')`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.LoadIssueSessions(t.Context())
			return err
		}},
		{"session end", sessionRecord, []string{`INSERT INTO issue_sessions VALUES('session','{"Ref":"other","Ended":"16 Nov 2026"}')`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			return retainSessionEnds(t.Context(), tx, []string{"session"}, stateport.IssueSessionRecord{Ref: "current"})
		}},
		{"lease expiry", leaseRecord, []string{`INSERT OR REPLACE INTO issue_leases(issue_id,value,released,observed) VALUES(93,'{"lease_session":"ref","expires_at":"16 Nov 2026"}',0,1)`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			return s.recoverIssueSessionActivity(t.Context(), map[string]stateport.IssueSessionRecord{"session": {Ref: "ref"}})
		}},
		{"issue memberships", issueRecord, []string{`INSERT INTO issue_milestones(issue_id,milestone_id) VALUES(93,'milestone')`}, func(t *testing.T, _ *Store, tx *sql.Tx) error {
			_, err := readIssueFacts(t.Context(), tx, nil)
			return err
		}},
		{"invitation reservation", invitationRecord, nil, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.reservationAvailable(invitationFor(s), stateport.InvitationReservation{Token: "mine", Until: s.options.Clock().Add(time.Minute)}, "other", "16 Nov 2026")
			return err
		}},
		{"run admission", admissionRecord, []string{`UPDATE runs SET admission=CAST('7' AS BLOB) WHERE id='` + run + `'`}, func(t *testing.T, s *Store, _ *sql.Tx) error {
			_, err := s.Run(t.Context(), run)
			return err
		}},
	} {
		t.Run(site.name, func(t *testing.T) {
			t.Parallel()
			path, _ := migrationFixturePath(t, 28)
			s, err := Open(t.Context(), path, testOptions())
			requireOK(t, err)
			defer s.Close()
			conn, err := s.writer.Conn(t.Context())
			requireOK(t, err)
			for _, change := range slices.Concat([]string{`PRAGMA foreign_keys=OFF`}, site.change, []string{`PRAGMA foreign_keys=ON`}) {
				_, err = conn.ExecContext(t.Context(), change)
				requireOK(t, err)
			}
			requireOK(t, conn.Close())
			tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			requireRecordFormat(t, site.read(t, s, tx), site.record)
		})
	}
}

// readCycle reads the first assist cycle of the fixture run that matches where.
func readCycle(where string) readKindSite {
	return func(t *testing.T, s *Store, _ *sql.Tx) error {
		q := stateport.HoldAction{RunID: "migration-run", Cycle: &stateport.AssistCycleChange{}}
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT node_id,pod_uid,hold_generation FROM assist_cycles WHERE run_id=? AND `+where+` ORDER BY seq LIMIT 1`, q.RunID).Scan(&q.NodeID, &q.PodUID, &q.Cycle.Generation))
		_, err := s.AssistCycle(t.Context(), q)
		return err
	}
}

func readLeaseRun(t *testing.T, _ *Store, tx *sql.Tx) error {
	_, err := readLeaseRuns(t.Context(), tx, claimMembers("origin/team/repo"))
	return err
}

func invitationFor(s *Store) model.Invitation {
	return model.Invitation{ID: "invite", ExpiresAt: s.options.Clock().Add(time.Hour)}
}

// The claim read of hold statistics names the run record whose times it
// cannot read. SQLite accepts the space-separated finish time, so the run
// stays in the window and reaches the decode.
func TestClaimRunTimesNameTheRunRecord(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"created_at", "finished_at"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			s, repos := planStatisticsFixture(t, 200)
			now := s.options.Clock().UTC()
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.`+field+`',?) WHERE id='plan-10'`, now.Add(-time.Minute).Format("2006-01-02 15:04:05"))
			requireOK(t, err)
			tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
			requireOK(t, err)
			defer func() { _ = tx.Rollback() }()
			_, err = statsClaimRunEnds(t.Context(), tx, claimMembers(repos...), now)
			requireRecordFormat(t, err, runRecord)
		})
	}
}

// A trim reads the run's recorded archive handoff after the purge checks.
func TestArchiveTrimNamesTheArchiveRecord(t *testing.T) {
	t.Parallel()
	f := newPurgeStateFixture(t, false)
	for _, handoff := range []string{"7", "{}"} {
		execute(t, f.db.writer, `UPDATE runs SET archive_handoff='`+handoff+`' WHERE id='`+f.run.ID+`'`)
		_, err := f.db.BeginArchiveTrim(t.Context(), f.run.ID)
		requireRecordFormat(t, err, archiveRecord)
	}
}

// A purge record of another archive version, or one that fails the snapshot
// check it was admitted under, cannot be read by this release.
func TestArchiveStateNamesTheArchiveRecord(t *testing.T) {
	t.Parallel()
	f := newPurgeStateFixture(t, false)
	f.transfer(t)
	_, err := f.db.ArchiveState(t.Context(), "run")
	requireOK(t, err)
	for _, change := range []string{`UPDATE purge SET version=version+1`, `UPDATE purge SET version=version-1,snapshot='{}'`} {
		execute(t, f.db.writer, change)
		_, err := f.db.ArchiveState(t.Context(), "run")
		requireRecordFormat(t, err, archiveRecord)
	}
}
