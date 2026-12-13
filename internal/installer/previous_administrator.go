package installer

import (
	"crypto/tls"
	"crypto/x509"
	"path/filepath"
	"strings"
	"time"
)

// PreviousAdministrator returns the retained, CA-verified identity of a pending
// handoff. It reads confined files and never publishes or changes authority.
func (c *ConfigDir) PreviousAdministrator(now time.Time) (Profile, error) {
	p, err := c.profile()
	if err != nil || !p.BootstrapPending || p.PreviousAdminKey == "" {
		return Profile{}, problem("custody", err)
	}
	return c.previousAdministrator(p, now)
}

// GitAdministrator keeps the predecessor active until replacement readiness.
// Both the selected identity and the pending fact come from one profile read.
func (c *ConfigDir) GitAdministrator(now time.Time) (Profile, bool, error) {
	p, err := c.profile()
	if err != nil || !p.BootstrapPending || p.PreviousAdminKey == "" || p.PreviousAdminKey == p.AdminKey {
		return p, false, err
	}
	p, err = c.previousAdministrator(p, now)
	return p, err == nil, err
}

func (c *ConfigDir) previousAdministrator(p Profile, now time.Time) (Profile, error) {
	key, err := c.read(filepath.Base(p.PreviousAdminKey))
	if err != nil {
		return Profile{}, problem("custody", err)
	}
	defer clear(key)
	roots, err := profileCAPool(p)
	if err != nil {
		return Profile{}, err
	}
	paths, err := EarlierCredentials(p)
	if err != nil {
		return Profile{}, problem("custody", err)
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if !strings.HasPrefix(name, "admin-") || !strings.HasSuffix(name, ".crt") {
			continue
		}
		cert, err := c.read(name)
		if err != nil {
			return Profile{}, problem("custody", err)
		}
		if !verifiedAdministratorCertificate(cert, key, roots, now) {
			continue
		}
		p.AdminKey, p.AdminCert = p.PreviousAdminKey, path
		return p, nil
	}
	return Profile{}, problem("custody", nil)
}

func verifiedAdministratorCertificate(cert, key []byte, roots *x509.CertPool, now time.Time) bool {
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return false
	}
	_, err = leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	return err == nil
}
