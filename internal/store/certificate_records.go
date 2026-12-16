package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// Schema 27 keeps one certificate record per key: the digest of the certificate the server
// last issued (empty for the installer's own administrator certificate) and its lifetime in
// nanoseconds. Self-renewal reads it and replaces it only while it is unchanged.
const certificateRecordSchema = `
CREATE TABLE certificate_records(
 fingerprint TEXT PRIMARY KEY REFERENCES keys(fingerprint),
 certificate TEXT NOT NULL CHECK(certificate='' OR length(certificate)=64),
 ttl INTEGER NOT NULL CHECK(ttl>0)
) WITHOUT ROWID;
`

// The current installation administrator gets the record install would have written; other
// keys have no record and renew only after an administrator's uplink_cert.
func migrateCertificateRecords(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, certificateRecordSchema); err != nil {
		return databaseError(err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO certificate_records SELECT k.fingerprint,'',? FROM install_admin i
JOIN keys k ON k.fingerprint=i.fingerprint WHERE k.revoked=0 AND k.expires_at IS NULL`, int64(stateport.InstallAdminTTL))
	return databaseError(err)
}

// validRecord accepts an empty certificate only for a certificate issued outside the server.
func validRecord(v stateport.CertificateRecord, outside bool) bool {
	return v.TTL > 0 && (validDigest(v.Certificate) || outside && v.Certificate == "")
}

func writeCertificateRecord(ctx context.Context, tx *sql.Tx, fingerprint string, v stateport.CertificateRecord) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO certificate_records VALUES(?,?,?)
ON CONFLICT(fingerprint) DO UPDATE SET certificate=excluded.certificate,ttl=excluded.ttl`, fingerprint, v.Certificate, int64(v.TTL))
	return databaseError(err)
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readCertificateRecord(ctx context.Context, q rowQuerier, fingerprint string) (stateport.CertificateRecord, bool, error) {
	var v stateport.CertificateRecord
	var ttl int64
	err := q.QueryRowContext(ctx, `SELECT certificate,ttl FROM certificate_records WHERE fingerprint=?`, fingerprint).Scan(&v.Certificate, &ttl)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, nil
	}
	if err != nil {
		return v, false, databaseError(err)
	}
	v.TTL = time.Duration(ttl)
	return v, true, nil
}

// CertificateRecord is the key's certificate record; false when the key has none.
func (s *Store) CertificateRecord(ctx context.Context, fingerprint string) (stateport.CertificateRecord, bool, error) {
	return readCertificateRecord(ctx, s.readers, fingerprint)
}

// replacesRecord admits an administrator's binding (nil expected) or a renewal whose record
// is still the stored one.
func replacesRecord(ctx context.Context, tx *sql.Tx, fingerprint string, expected *stateport.CertificateRecord) error {
	if expected == nil {
		return nil
	}
	current, found, err := readCertificateRecord(ctx, tx, fingerprint)
	if err != nil {
		return err
	}
	if !found || current != *expected {
		return refuse(conflict, nil)
	}
	return nil
}
