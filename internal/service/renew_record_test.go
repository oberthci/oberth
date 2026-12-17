package service_test

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/store"
	"golang.org/x/crypto/ssh"
)

// Renewals keep the recorded TTL exactly, also a fractional one, and a shorter requested
// TTL becomes the new limit: the TTL never grows over repeated renewals.
func TestRenewalTTLNeverGrows(t *testing.T) {
	p := people(t)
	enrolled := time.Hour + 59*time.Minute + 30*time.Second + 500*time.Millisecond
	lane := enrollPushLane(t, p, "lane-host", enrolled.String())
	requireLaneRecord(t, p, lane, enrolled)
	for range 3 {
		p.f.offset.Add(int64(30*time.Minute + 700*time.Millisecond))
		lane = renewedLane(t, p, lane, renewPushLane(t, p, lane))
		requireLaneRecord(t, p, lane, enrolled)
		if got := lane.leaf.NotAfter.Sub(p.f.c.Now()); got > enrolled {
			t.Fatal("renewed certificate outlives the recorded TTL", got)
		}
	}
	shorter := time.Hour + 30*time.Minute + 15*time.Second
	call, err := p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr, TTL: shorter.String()})
	renewed, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("shorter renewal refused", err)
	}
	lane = renewedLane(t, p, lane, pushLeaf(t, renewed.Certificate))
	requireLaneRecord(t, p, lane, shorter)
	p.f.offset.Add(int64(10 * time.Minute))
	_, err = p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr, TTL: enrolled.String()})
	requireCode(t, err, publicerr.InvalidInput)
	lane = renewedLane(t, p, lane, renewPushLane(t, p, lane))
	requireLaneRecord(t, p, lane, shorter)
}

// Certificates with the same expiry are distinct issuances: only the recorded one renews.
func TestRenewalNeedsRecordedCertificateNotExpiry(t *testing.T) {
	p := people(t)
	lane := enrollPushLane(t, p, "lane-host", "720h")
	reissue := func() pushLane {
		call, err := p.f.s.PrepareUplinkCert(t.Context(), adminCaller(), apicontract.UplinkCertArgs{Identity: lane.who.Identity, Fingerprint: lane.who.Fingerprint, CSR: lane.csr, TTL: "720h"})
		issued, err := execute(t.Context(), call, err)
		if err != nil {
			t.Fatal(err)
		}
		return renewedLane(t, p, lane, pushLeaf(t, issued.Certificate))
	}
	older, newer := reissue(), reissue()
	if !older.leaf.NotAfter.Equal(newer.leaf.NotAfter) || !lane.leaf.NotAfter.Equal(newer.leaf.NotAfter) {
		t.Fatal("reissues differ in expiry", lane.leaf.NotAfter, older.leaf.NotAfter, newer.leaf.NotAfter)
	}
	p.f.offset.Add(int64(time.Hour))
	issued := len(p.issuer.Identities)
	for _, stale := range []pushLane{lane, older} {
		_, err := p.f.s.PrepareClientRenew(t.Context(), stale.caller(t), apicontract.ClientRenewArgs{CSR: stale.csr})
		requireCode(t, err, publicerr.Forbidden)
	}
	if len(p.issuer.Identities) != issued {
		t.Fatal("stale certificates reached the issuer", p.issuer.Identities)
	}
	renewPushLane(t, p, newer)
}

// An administrator's reissue committed between the renewal's check and its commit wins:
// the renewal refuses and the reissued record and expiry stay.
func TestRenewalRefusesAfterConcurrentReissue(t *testing.T) {
	p := people(t)
	lane := enrollPushLane(t, p, "lane-host", "720h")
	racing := &reissueBeforeRenewal{Store: p.state}
	p.f.c.People.Enrollment = racing
	p.f.restart(t)
	var reissued stateport.CertificateBinding
	racing.reissue = func(ctx context.Context) error {
		_, leaf, err := p.issuer.Issue(lane.who.Identity, []byte(lane.csr), 24*time.Hour)
		if err != nil {
			return err
		}
		reissued = stateport.CertificateBinding{Fingerprint: lane.who.Fingerprint, SPKI: pushSPKI(leaf), ExpiresAt: leaf.NotAfter, Record: stateport.CertificateRecord{Certificate: clientcert.Digest(leaf), TTL: 24 * time.Hour}}
		return p.state.AddCertificatePin(ctx, stateport.Action{Actor: "operator"}, reissued)
	}
	p.f.offset.Add(int64(time.Hour))
	call, err := p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr})
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.Forbidden)
	record, found, err := p.state.CertificateRecord(t.Context(), lane.who.Fingerprint)
	if err != nil || !found || reissued.Record.Certificate == "" || record != reissued.Record {
		t.Fatal("renewal replaced the concurrent reissue", record, err)
	}
	key, err := p.state.Key(t.Context(), lane.who.Fingerprint)
	if err != nil || !key.ExpiresAt.Equal(reissued.ExpiresAt) {
		t.Fatal("refused renewal moved the expiry", key.ExpiresAt, err)
	}
}

// reissueBeforeRenewal commits an administrator's reissue just before a renewal's commit.
type reissueBeforeRenewal struct {
	*store.Store
	reissue func(context.Context) error
}

func (r *reissueBeforeRenewal) AddCertificatePin(ctx context.Context, a stateport.Action, v stateport.CertificateBinding) error {
	if v.Replaces != nil && r.reissue != nil {
		reissue := r.reissue
		r.reissue = nil
		if err := reissue(ctx); err != nil {
			return err
		}
	}
	return r.Store.AddCertificatePin(ctx, a, v)
}

// The installer's administrator certificate renews once from its install record, for at most
// a year; from then on only the certificate the server recorded renews.
func TestInstallAdminRenewsFromInstallRecord(t *testing.T) {
	p := people(t)
	csr, pub := publicKeys(t)
	_, outside, err := p.issuer.Issue("install-admin", []byte(csr), stateport.InstallAdminTTL)
	if err != nil {
		t.Fatal(err)
	}
	_, push := publicKeys(t)
	if err = p.f.s.InstallAdmin(t.Context(), []byte(pub), []byte(push)); err != nil {
		t.Fatal(err)
	}
	who := installedActor(t, p, pushSPKI(outside))
	p.f.store.Actors[who.Fingerprint] = who
	installed := renewedLane(t, p, pushLane{who: who, csr: csr}, outside)
	p.f.offset.Add(int64(time.Hour))
	call, err := p.f.s.PrepareClientRenew(t.Context(), installed.caller(t), apicontract.ClientRenewArgs{CSR: csr})
	result, err := execute(t.Context(), call, err)
	if err != nil || result.Identity != "install-admin" || !result.Admin {
		t.Fatal("installed administrator could not renew", result, err)
	}
	renewed := renewedLane(t, p, installed, pushLeaf(t, result.Certificate))
	requireLaneRecord(t, p, renewed, stateport.InstallAdminTTL)
	_, err = p.f.s.PrepareClientRenew(t.Context(), installed.caller(t), apicontract.ClientRenewArgs{CSR: csr})
	requireCode(t, err, publicerr.Forbidden)
	call, err = p.f.s.PrepareClientRenew(t.Context(), renewed.caller(t), apicontract.ClientRenewArgs{CSR: csr})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal("renewed administrator certificate could not renew", err)
	}
}

// A key without a record (enrolled before schema 27) renews only after an administrator's
// uplink_cert writes one.
func TestRenewalWithoutRecordNeedsReissue(t *testing.T) {
	p := people(t)
	csr, sshKey := publicKeys(t)
	fingerprint, err := sshFingerprintOf(sshKey)
	if err != nil {
		t.Fatal(err)
	}
	_, leaf, err := p.issuer.Issue("legacy-lane", []byte(csr), 720*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	key := stateport.Key{Fingerprint: fingerprint, Identity: "legacy-lane", Kind: "agent", ParkOnPush: true, Scope: pushScope(), ExpiresAt: leaf.NotAfter}
	if err = p.state.RegisterIdentity(t.Context(), stateport.Action{Actor: "operator"}, stateport.IdentityRegistration{Key: key, SPKI: base64.StdEncoding.EncodeToString(leaf.RawSubjectPublicKeyInfo)}); err != nil {
		t.Fatal(err)
	}
	who, err := p.state.AuthenticateCertificate(t.Context(), 0, pushSPKI(leaf))
	if err != nil {
		t.Fatal(err)
	}
	p.f.store.Actors[who.Fingerprint] = who
	lane := renewedLane(t, p, pushLane{who: who, csr: csr}, leaf)
	issued := len(p.issuer.Identities)
	_, err = p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: csr})
	requireCode(t, err, publicerr.Forbidden)
	if publicerr.Classify(err).Reason() != "This certificate has no renewal record." ||
		publicerr.Classify(err).Remedy() != "Ask an administrator to run oberth uplink cert --identity <identity> --fingerprint <fingerprint> --csr '<csr>'." || len(p.issuer.Identities) != issued {
		t.Fatal("record-less renewal was not refused before issuing", err)
	}
	call, err := p.f.s.PrepareUplinkCert(t.Context(), adminCaller(), apicontract.UplinkCertArgs{Identity: who.Identity, Fingerprint: who.Fingerprint, CSR: csr, TTL: "720h"})
	reissued, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	lane = renewedLane(t, p, lane, pushLeaf(t, reissued.Certificate))
	p.f.offset.Add(int64(time.Hour))
	renewPushLane(t, p, lane)
}

func requireLaneRecord(t *testing.T, p *peopleFixture, lane pushLane, ttl time.Duration) {
	t.Helper()
	record, found, err := p.state.CertificateRecord(t.Context(), lane.who.Fingerprint)
	if err != nil || !found || record.TTL != ttl || record.Certificate != clientcert.Digest(lane.leaf) {
		t.Fatal("certificate record does not name the current certificate and TTL", record, found, err, ttl)
	}
}

func sshFingerprintOf(authorized string) (string, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorized))
	if err != nil {
		return "", err
	}
	return ssh.FingerprintSHA256(key), nil
}
