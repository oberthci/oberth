package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

//nolint:gochecknoglobals // Shared fixture value for certificate bindings in store tests.
var testCertificateRecord = stateport.CertificateRecord{Certificate: strings.Repeat("f", 64), TTL: time.Hour}

// A renewal commits only while the record it was checked against is still stored. An
// administrator's reissue in between, or a renewal from an older record, refuses and
// changes nothing; the administrator's binding needs no expected record.
func TestRenewalCommitsOnlyOverCheckedRecord(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	action := stateport.Action{Actor: "operator"}
	pin, expiry := publicPin(t), s.options.Clock().Add(time.Hour)
	key := stateport.Key{Fingerprint: "lane-key", Identity: "lane", Kind: "agent", ParkOnPush: true, Scope: []string{"origin"}, ExpiresAt: expiry}
	first := stateport.CertificateRecord{Certificate: strings.Repeat("a", 64), TTL: 2 * time.Hour}
	requireOK(t, s.RegisterIdentity(t.Context(), action, stateport.IdentityRegistration{Key: key, SPKI: pin, Record: &first}))
	requireRecord(t, s, key.Fingerprint, first)

	bind := func(record stateport.CertificateRecord, replaces *stateport.CertificateRecord, at time.Time) error {
		return s.AddCertificatePin(t.Context(), action, stateport.CertificateBinding{Fingerprint: key.Fingerprint, SPKI: pin, ExpiresAt: at, Record: record, Replaces: replaces})
	}
	renewed := stateport.CertificateRecord{Certificate: strings.Repeat("b", 64), TTL: 90 * time.Minute}
	requireOK(t, bind(renewed, &first, expiry.Add(time.Hour)))
	requireRecord(t, s, key.Fingerprint, renewed)

	admin := stateport.CertificateRecord{Certificate: strings.Repeat("c", 64), TTL: 3 * time.Hour}
	requireOK(t, bind(admin, nil, expiry.Add(2*time.Hour)))
	audits := auditRows(t, s)
	sameDigest := admin
	sameDigest.TTL = time.Hour
	for _, stale := range []stateport.CertificateRecord{first, renewed, sameDigest} {
		requireCode(t, bind(stateport.CertificateRecord{Certificate: strings.Repeat("d", 64), TTL: time.Hour}, &stale, expiry.Add(3*time.Hour)), publicerr.Conflict)
	}
	requireRecord(t, s, key.Fingerprint, admin)
	got, err := s.Key(t.Context(), key.Fingerprint)
	requireOK(t, err)
	if !got.ExpiresAt.Equal(expiry.Add(2*time.Hour)) || auditRows(t, s) != audits {
		t.Fatal("refused renewal changed the key", got.ExpiresAt)
	}
	requireCode(t, bind(stateport.CertificateRecord{TTL: time.Hour}, nil, expiry), publicerr.InvalidInput)
}

// Install records the installer's own certificate without a digest; the first renewal from
// it records the server's certificate, after which the empty record no longer matches.
func TestInstallAdminRecordRenewsOnce(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	action := stateport.Action{Actor: "installation"}
	pin, expiry := publicPin(t), s.options.Clock().Add(time.Hour)
	installed := stateport.CertificateRecord{TTL: stateport.InstallAdminTTL}
	key := stateport.Key{Fingerprint: "install-key", Identity: "install-admin", Kind: "installer", Admin: true}
	requireOK(t, s.InstallAdmin(t.Context(), action, stateport.IdentityRegistration{Key: key, SPKI: pin, Record: &installed}))
	requireRecord(t, s, key.Fingerprint, installed)
	renewed := stateport.CertificateRecord{Certificate: strings.Repeat("b", 64), TTL: stateport.InstallAdminTTL}
	bind := func(replaces stateport.CertificateRecord) error {
		return s.AddCertificatePin(t.Context(), action, stateport.CertificateBinding{Fingerprint: key.Fingerprint, SPKI: pin, ExpiresAt: expiry, Record: renewed, Replaces: &replaces})
	}
	requireOK(t, bind(installed))
	requireRecord(t, s, key.Fingerprint, renewed)
	requireCode(t, bind(installed), publicerr.Conflict)
	other := stateport.Key{Fingerprint: "agent-key", Identity: "agent", Kind: "agent", ParkOnPush: true, Scope: []string{"origin"}}
	requireCode(t, s.RegisterIdentity(t.Context(), action, stateport.IdentityRegistration{Key: other, SPKI: pin, Record: &installed}), publicerr.InvalidInput)
}

func requireRecord(t *testing.T, s *Store, fingerprint string, want stateport.CertificateRecord) {
	t.Helper()
	got, found, err := s.CertificateRecord(t.Context(), fingerprint)
	requireOK(t, err)
	if !found || got != want {
		t.Fatalf("certificate record %+v (found %v), want %+v", got, found, want)
	}
}

func auditRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit`).Scan(&n))
	return n
}
