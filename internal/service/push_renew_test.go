package service_test

import (
	"crypto/x509"
	"encoding/base64"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/publicerr"
)

type pushLane struct {
	who  actor.Actor
	csr  string
	leaf *x509.Certificate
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
	if _, err = p.f.s.PrepareClientRenew(t.Context(), apicontract.Caller{Actor: lane.who}, apicontract.ClientRenewArgs{CSR: lane.csr}); err == nil {
		t.Fatal("revoked push-only identity renewed")
	}

	expiring := enrollPushLane(t, p, "lane-expiring", "1h")
	p.f.offset.Add(int64(expiring.leaf.NotAfter.Sub(p.f.c.Now())))
	if _, err = p.state.AuthenticateCertificate(t.Context(), 0, pushSPKI(expiring.leaf)); err == nil {
		t.Fatal("expired push-only certificate still authenticates")
	}
	_, err = p.f.s.PrepareClientRenew(t.Context(), apicontract.Caller{Actor: expiring.who}, apicontract.ClientRenewArgs{CSR: expiring.csr})
	requireCode(t, err, publicerr.Forbidden)
	if len(p.issuer.Identities) != issued+2 {
		t.Fatal("refused renewals reached the issuer", p.issuer.Identities)
	}
}

// renewPushLane renews with the enrollment request, which claims another name and DNS entry.
func renewPushLane(t *testing.T, p *peopleFixture, lane pushLane) *x509.Certificate {
	t.Helper()
	call, err := p.f.s.PrepareClientRenew(t.Context(), apicontract.Caller{Actor: lane.who}, apicontract.ClientRenewArgs{CSR: lane.csr})
	renewed, err := execute(t.Context(), call, err)
	if err != nil || renewed.Identity != lane.who.Identity || renewed.Admin || !slices.Equal(renewed.Scope, pushScope()) {
		t.Fatal("push-only renewal refused or changed its identity", renewed, err)
	}
	leaf := pushLeaf(t, renewed.Certificate)
	if leaf.Subject.CommonName != lane.who.Identity || len(leaf.DNSNames) != 0 || !leaf.NotAfter.After(lane.leaf.NotAfter) {
		t.Fatal("renewed certificate trusted the request or kept the old lifetime", leaf.Subject, leaf.DNSNames)
	}
	return leaf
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
	return pushLane{who: who, csr: csr, leaf: leaf}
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
