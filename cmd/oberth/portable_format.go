package main

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
)

// The authenticated stream consists of a header, ordered issue import files
// and logical step values. Each line is a canonical Go JSON encoding. There
// are no path names to extract or credentials to adopt from the source.
const portableFormat = "oberth-portable/v1"

type portableHeader struct {
	Format  string    `json:"format"`
	Created time.Time `json:"created"`
	Only    string    `json:"only"`
	Parts   int       `json:"parts"`
	Issues  int       `json:"issues"`
	Secrets int       `json:"secrets"`
}

type portableSecret struct {
	Target apicontract.SecretPutArgs `json:"target"`
	Scope  apicontract.SecretScope   `json:"scope"`
	Value  []byte                    `json:"value"`
}

type portableArchive struct {
	header  portableHeader
	parts   []string
	secrets []portableSecret
	size    int
}

func (a *portableArchive) clear() {
	for _, secret := range a.secrets {
		clear(secret.Value)
	}
	*a = portableArchive{}
}

func (h portableHeader) scope() string {
	if h.Only != "" {
		return h.Only
	}
	return "issues and secrets"
}

func validPortableSelection(only string) bool {
	return only == "" || only == "issues" || only == "secrets"
}

func (a *portableArchive) selectOnly(only string) error {
	if only == "" {
		return nil
	}
	if a.header.Only != "" && only != a.header.Only {
		return installationProblem("Component missing from backup.", "Choose a component listed by backup verify or omit --only.")
	}
	a.header.Only = only
	if only == "issues" {
		for _, secret := range a.secrets {
			clear(secret.Value)
		}
		a.secrets = nil
		a.header.Secrets = 0
	} else {
		a.parts = nil
		a.header.Parts, a.header.Issues = 0, 0
	}
	return nil
}

func portableInvalid() error {
	return installationProblem("Invalid portable backup contents.", "Choose an intact supported archive with complete issue records and valid secret scopes.")
}

func portableSize() error {
	return installationProblem("Portable backup exceeds 64 MiB.", "Select one component with --only or use a full installation backup.")
}

func (a *portableArchive) encode() ([]byte, error) {
	if err := a.validate(); err != nil {
		return nil, err
	}
	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	if err := enc.Encode(a.header); err != nil {
		return nil, portableInvalid()
	}
	for _, part := range a.parts {
		if err := enc.Encode(part); err != nil {
			return nil, portableInvalid()
		}
		if raw.Len() > installer.PortableBytes {
			return nil, portableSize()
		}
	}
	for _, secret := range a.secrets {
		if err := enc.Encode(secret); err != nil {
			clear(raw.Bytes())
			return nil, portableInvalid()
		}
		if raw.Len() > installer.PortableBytes {
			clear(raw.Bytes())
			return nil, portableSize()
		}
	}
	return raw.Bytes(), nil
}

func decodePortableLine(raw *[]byte, dst any) bool {
	line, rest, ok := bytes.Cut(*raw, []byte{'\n'})
	if !ok || len(line) > apicontract.SecretBodyBytes || json.Unmarshal(line, dst) != nil {
		return false
	}
	// Reject duplicates, case aliases, trailing data and unknown fields.
	canonical, err := json.Marshal(dst)
	defer clear(canonical)
	*raw = rest
	return err == nil && bytes.Equal(canonical, line)
}

func (a *portableArchive) decode(raw []byte) error {
	if !decodePortableLine(&raw, &a.header) || !a.header.valid() {
		return portableInvalid()
	}
	for range a.header.Parts {
		var part string
		if !decodePortableLine(&raw, &part) {
			return portableInvalid()
		}
		a.parts = append(a.parts, part)
	}
	for range a.header.Secrets {
		var secret portableSecret
		if !decodePortableLine(&raw, &secret) {
			clear(secret.Value)
			return portableInvalid()
		}
		a.secrets = append(a.secrets, secret)
	}
	if len(raw) != 0 {
		return portableInvalid()
	}
	return a.validate()
}

func (h portableHeader) valid() bool {
	return h.Format == portableFormat && !h.Created.IsZero() && validPortableSelection(h.Only) &&
		h.Parts >= 0 && h.Issues >= h.Parts && h.Secrets >= 0 &&
		(h.Only != "issues" || h.Secrets == 0) && (h.Only != "secrets" || h.Issues == 0)
}

func (a *portableArchive) validate() error {
	if !a.header.valid() || len(a.parts) != a.header.Parts || len(a.secrets) != a.header.Secrets {
		return portableInvalid()
	}
	if err := a.checkIssues(); err != nil {
		return err
	}
	seen := map[apicontract.SecretPutArgs]bool{}
	for _, v := range a.secrets {
		if seen[v.Target] || v.Value == nil || len(v.Value) > model.MaxSecretValueBytes {
			return portableInvalid()
		}
		if _, err := service.SecretAccounts(v.Target, v.Scope); err != nil {
			return portableInvalid()
		}
		seen[v.Target] = true
	}
	return nil
}
