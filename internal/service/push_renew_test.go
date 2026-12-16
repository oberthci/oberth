package service_test

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/publicerr"
)

// pushLane is a ":push" uplink and the certificate it currently presents.
type pushLane struct {
	who         actor.Actor
	csr         string
	certificate string
	leaf        *x509.Certificate
}

func (l pushLane) caller(t *testing.T) apicontract.Caller {
	t.Helper()
	return certificateCaller(t, l.who, l.certificate)
}

// A ":push" lane renews its own certificate with the same identity, key and scope only.
func TestPushOnlyRenewalKeepsScopeAndNeedsLiveKey(t *testing.T) {
	p := people(t)
	lane := enrollPushLane(t, p, "lane-host", "720h")
	p.f.offset.Add(int64(24 * 24 * time.Hour))
	issued := len(p.issuer.Identities)
	assertPushScopeKept(t, p, lane, renewPushLane(t, p, lane))
	if len(p.issuer.Identities) != issued+1 || p.issuer.Identities[issued] != lane.who.Identity {
		t.Fatal("issuer used another identity", p.issuer.Identities)
	}

	for _, method := range []string{"bearer", "ssh"} {
		other := lane.who
		other.AuthMethod = method
		p.f.store.Actors[other.Fingerprint] = other
		_, err := p.f.s.PrepareClientRenew(t.Context(), apicontract.Caller{Actor: other}, apicontract.ClientRenewArgs{CSR: lane.csr})
		requireCode(t, err, publicerr.Forbidden)
	}
	p.f.store.Actors[lane.who.Fingerprint] = lane.who

	call, err := p.f.s.PrepareUplinkRevoke(t.Context(), adminCaller(), apicontract.UplinkRevokeArgs{Identity: lane.who.Identity, Fingerprint: lane.who.Fingerprint})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	if _, err = p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr}); err == nil {
		t.Fatal("revoked push-only identity renewed")
	}

	expiring := enrollPushLane(t, p, "lane-expiring", "1h")
	p.f.offset.Add(int64(expiring.leaf.NotAfter.Sub(p.f.c.Now())))
	if _, err = p.state.AuthenticateCertificate(t.Context(), 0, pushSPKI(expiring.leaf)); err == nil {
		t.Fatal("expired push-only certificate still authenticates")
	}
	_, err = p.f.s.PrepareClientRenew(t.Context(), expiring.caller(t), apicontract.ClientRenewArgs{CSR: expiring.csr})
	requireCode(t, err, publicerr.Forbidden)
	if len(p.issuer.Identities) != issued+2 {
		t.Fatal("refused renewals reached the issuer", p.issuer.Identities)
	}
}

// Self-renewal keeps the operator's enrollment lifetime, also for the shared SSH key expiry,
// and never certifies another public key.
func TestSelfRenewalKeepsLifetimeAndKey(t *testing.T) {
	p := people(t)
	lane := enrollPushLane(t, p, "lane-host", "720h")
	for range 2 {
		p.f.offset.Add(int64(24 * 24 * time.Hour))
		lane = renewedLane(t, p, lane, renewPushLane(t, p, lane))
		if got := lane.leaf.NotAfter.Sub(p.f.c.Now()); got != 720*time.Hour {
			t.Fatal("omitted ttl did not keep the enrolled lifetime", got)
		}
		ssh, err := p.state.SSHKey(t.Context(), lane.who.Fingerprint)
		if err != nil || !ssh.ExpiresAt.Equal(lane.leaf.NotAfter) {
			t.Fatal("SSH expiry outgrew the renewed certificate", ssh.ExpiresAt, err)
		}
	}
	issued := len(p.issuer.Identities)
	before, err := p.state.Key(t.Context(), lane.who.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := publicKeys(t)
	refusals := []struct {
		args apicontract.ClientRenewArgs
		code publicerr.Code
	}{
		{apicontract.ClientRenewArgs{CSR: lane.csr, TTL: "2160h"}, publicerr.InvalidInput},
		{apicontract.ClientRenewArgs{CSR: lane.csr, TTL: "721h"}, publicerr.InvalidInput},
		{apicontract.ClientRenewArgs{CSR: other}, publicerr.Forbidden},
		{apicontract.ClientRenewArgs{CSR: other, TTL: "24h"}, publicerr.Forbidden},
	}
	for _, refused := range refusals {
		_, err = p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), refused.args)
		requireCode(t, err, refused.code)
	}
	after, err := p.state.Key(t.Context(), lane.who.Fingerprint)
	if err != nil || len(p.issuer.Identities) != issued || !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Fatal("refused renewal issued or moved the expiry", p.issuer.Identities, after.ExpiresAt, err)
	}

	call, err := p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr, TTL: "24h"})
	shorter, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("shorter renewal refused", err)
	}
	stale := lane
	lane = renewedLane(t, p, lane, pushLeaf(t, shorter.Certificate))
	if got := lane.leaf.NotAfter.Sub(p.f.c.Now()); got != 24*time.Hour {
		t.Fatal("explicit ttl ignored", got)
	}
	_, err = p.f.s.PrepareClientRenew(t.Context(), stale.caller(t), apicontract.ClientRenewArgs{CSR: stale.csr})
	requireCode(t, err, publicerr.Forbidden)
	_, err = p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr, TTL: "25h"})
	requireCode(t, err, publicerr.InvalidInput)
}

// renewPushLane renews with the enrollment request, which claims another name and DNS entry.
func renewPushLane(t *testing.T, p *peopleFixture, lane pushLane) *x509.Certificate {
	t.Helper()
	call, err := p.f.s.PrepareClientRenew(t.Context(), lane.caller(t), apicontract.ClientRenewArgs{CSR: lane.csr})
	renewed, err := execute(t.Context(), call, err)
	if err != nil || renewed.Identity != lane.who.Identity || renewed.Admin || !slices.Equal(renewed.Scope, pushScope()) {
		t.Fatal("push-only renewal refused or changed its identity", renewed, err)
	}
	leaf := pushLeaf(t, renewed.Certificate)
	if leaf.Subject.CommonName != lane.who.Identity || len(leaf.DNSNames) != 0 || !leaf.NotAfter.After(lane.leaf.NotAfter) {
		t.Fatal("renewed certificate trusted the request or kept the old expiry", leaf.Subject, leaf.DNSNames)
	}
	return leaf
}

// renewedLane is the lane presenting its renewed certificate, as oberth renew installs it.
func renewedLane(t *testing.T, p *peopleFixture, lane pushLane, leaf *x509.Certificate) pushLane {
	t.Helper()
	certificate := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}))
	if _, err := p.state.AuthenticateCertificate(t.Context(), 0, pushSPKI(leaf)); err != nil {
		t.Fatal("renewed certificate does not authenticate", err)
	}
	lane.certificate, lane.leaf = certificate, leaf
	return lane
}

func assertPushScopeKept(t *testing.T, p *peopleFixture, lane pushLane, leaf *x509.Certificate) {
	t.Helper()
	again, err := p.state.AuthenticateCertificate(t.Context(), 0, pushSPKI(leaf))
	if err != nil || again.Fingerprint != lane.who.Fingerprint || !samePushAuthority(again.Identity, again.Admin, again.Scope, lane.who.Identity) {
		t.Fatal("renewed certificate authenticates a wider identity", again, err)
	}
	key, err := p.state.Key(t.Context(), lane.who.Fingerprint)
	if err != nil || !key.ExpiresAt.Equal(leaf.NotAfter) || !samePushAuthority(key.Identity, key.Admin, key.Scope, lane.who.Identity) {
		t.Fatal("renewal changed the stored key", key, err)
	}
	for _, name := range []string{"run_rerun", "uplink_list", "uplink_cert", "uplink_scope"} {
		if need, _ := apicontract.Required(name); need.Allows(again) {
			t.Fatal("renewed push-only identity gained", name)
		}
	}
}

func samePushAuthority(identity string, admin bool, scope []string, want string) bool {
	return identity == want && !admin && slices.Equal(scope, pushScope())
}

func pushScope() []string { return []string{":push", repository} }

func enrollPushLane(t *testing.T, p *peopleFixture, identity, ttl string) pushLane {
	t.Helper()
	csr, sshKey := publicKeys(t)
	call, err := p.f.s.PrepareUplinkAdd(t.Context(), adminCaller(), apicontract.UplinkAddArgs{Identity: identity, Scope: pushScope(), SshPublicKey: sshKey, CSR: csr, TTL: ttl})
	joined, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("push-only enrollment refused", err)
	}
	leaf := pushLeaf(t, joined.Certificate)
	who, err := p.state.AuthenticateCertificate(t.Context(), 0, pushSPKI(leaf))
	if err != nil || who.AuthMethod != "cert" || !who.PushOnly() {
		t.Fatal("push-only certificate did not authenticate", who, err)
	}
	p.f.store.Actors[who.Fingerprint] = who
	return pushLane{who: who, csr: csr, certificate: joined.Certificate, leaf: leaf}
}

func pushLeaf(t *testing.T, certificate string) *x509.Certificate {
	t.Helper()
	leaf, err := clientcert.ParseCertificate([]byte(certificate))
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func pushSPKI(leaf *x509.Certificate) string {
	return base64.StdEncoding.EncodeToString(leaf.RawSubjectPublicKeyInfo)
}
