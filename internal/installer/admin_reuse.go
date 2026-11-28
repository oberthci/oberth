package installer

import (
	"bytes"
	"path/filepath"

	"github.com/oberthci/oberth/internal/clientcert"
)

func (e *Engine) savedAdministrator(p *Plan) (admin, error) {
	old, err := e.Credentials.profile()
	p.previous = old
	if newAdministrator(old, err) {
		a, err := e.administrator(p.identities, nil)
		a.action = "Create local administrator key"
		return a, err
	}
	if err != nil {
		return admin{}, described("custody", err, e.Credentials.path)
	}
	ca, _ := clientcert.ParseCertificate(p.identities.CA.Data["tls.crt"])
	if old.CAPin != clientcert.Pin(ca) {
		return admin{}, described("profile-ca", nil, "Profile directory: "+e.Credentials.path)
	}
	raw, err := e.Credentials.read(filepath.Base(old.AdminKey))
	if err != nil {
		return admin{}, described("custody", err, old.AdminKey)
	}
	defer clear(raw)
	_, key, err := adminKey(e, raw)
	if err != nil {
		return admin{}, err
	}
	clear(key)
	if !old.BootstrapPending && !p.choices.keepAdministrator {
		raw = nil
	}
	a, err := e.administrator(p.identities, bytes.Clone(raw))
	if err != nil {
		clear(raw)
		return admin{}, err
	}
	a.action = "Rotate administrator key; revoke previous access"
	if old.BootstrapPending {
		a.action = "Complete pending administrator rotation"
	} else if p.choices.keepAdministrator {
		a.action = "Keep current administrator for rollback"
	}
	return a, nil
}

// A reviewed rotation cannot overwrite a profile another apply has published.
func (e *Engine) checkAdministratorPlan(p *Plan) error {
	current, err := e.Credentials.profile()
	if isAbsent(err) && p.previous.AdminKey == "" {
		return nil
	}
	if err != nil || current.AdminKey != p.previous.AdminKey || current.AdminCert != p.previous.AdminCert || current.BootstrapPending != p.previous.BootstrapPending || current.PreviousAdminKey != p.previous.PreviousAdminKey {
		return described("target", err, "Administrator profile changed after review; review again.")
	}
	return nil
}

func adminMatches(a admin, data map[string][]byte) bool {
	return bytes.Equal(a.public, data["admin.pub"]) && bytes.Equal(a.public, data["push.pub"])
}

func newAdministrator(old Profile, err error) bool {
	return isAbsent(err) || err == nil && old.answersOnly()
}
