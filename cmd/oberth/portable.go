package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"flag"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/installer"
)

func portableRequested(r installationRequest) bool {
	switch r.name {
	case "backup", "backup verify", "restore":
		return r.enabled("portable") || r.enabled("password-from-stdin") || flagProvided(r.flags, "only") ||
			r.text("store-token-file") != "" || r.enabled("accept-unverified-source") || r.text("ca-file") != ""
	}
	return false
}

func validPortableOptions(r installationRequest) bool {
	allowed := " password-from-stdin detail output "
	switch r.name {
	case "backup":
		allowed += "portable out dry-run only profile store-token-file config ca-file "
	case "backup verify":
		allowed += "from sha256 "
	case "restore":
		allowed += "from sha256 dry-run yes accept-unverified-source only profile "
	}
	var conflict bool
	r.flags.Visit(func(f *flag.Flag) {
		if !strings.Contains(allowed, " "+f.Name+" ") || f.Name == "only" && f.Value.String() == "" {
			conflict = true
		}
	})
	return !conflict && validPortableSelection(r.text("only"))
}

func checkPortableFlags(r installationRequest) error {
	if !validPortableOptions(r) {
		return installationProblem("Invalid portable backup options.", "Use --only issues or --only secrets if needed and omit installation and scheduling options.")
	}
	if r.name == "backup" {
		return checkPortableCreation(r)
	}
	if r.text("from") == "" {
		return installationProblem("Select a portable archive.", "Supply --from with the path to the archive.")
	}
	if !r.enabled("password-from-stdin") {
		return passwordProblem()
	}
	if r.name == "restore" {
		return checkPortableApply(r)
	}
	return nil
}

func checkPortableCreation(r installationRequest) error {
	preview := r.enabled("dry-run") && r.enabled("portable")
	if !r.enabled("password-from-stdin") && !preview {
		return passwordProblem()
	}
	config, ca := r.text("config") != "", r.text("ca-file") != ""
	if config != ca || (config || r.text("store-token-file") != "") && r.text("only") == "issues" {
		return installationProblem("Invalid store backup options.", "Use --config and --ca-file together for a separate store and omit store options with --only issues.")
	}
	return nil
}

func checkPortableApply(r installationRequest) error {
	accept, digest := r.enabled("accept-unverified-source"), r.text("sha256") != ""
	if !r.enabled("yes") {
		if accept || r.text("profile") != "" {
			return installationProblem("Portable review runs offline.", "Use --dry-run without target options or specify --yes with a destination profile.")
		}
		return nil
	}
	if r.enabled("dry-run") || r.text("profile") == "" || accept == digest {
		return installationProblem("Confirm the portable restore target.", "Use --profile and --yes with a saved --sha256 or, after reviewing the source, --accept-unverified-source.")
	}
	return nil
}

func passwordProblem() error {
	return installationProblem("A single password line is required.", "Use --password-from-stdin with a pipe or file containing one nonempty line of at most 4096 bytes.")
}

func readPassword(ctx context.Context, in io.Reader) ([]byte, error) {
	if in == nil || installationTerminal(in) {
		return nil, passwordProblem()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	stop := watchInstallationInput(ctx, in)
	defer stop()
	raw, err := io.ReadAll(io.LimitReader(in, 4099))
	pass := raw
	if bytes.HasSuffix(raw, []byte("\n")) {
		pass = bytes.TrimSuffix(raw[:len(raw)-1], []byte("\r"))
	}
	if err != nil || ctx.Err() != nil || len(pass) == 0 || len(pass) > 4096 || bytes.ContainsAny(pass, "\r\n\x00") {
		clear(raw)
		return nil, passwordProblem()
	}
	return pass, nil
}

func (a application) runPortable(ctx context.Context, r installationRequest, in io.Reader, out io.Writer) error {
	if err := checkPortableFlags(r); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(client.WithoutReconnect(ctx), 10*time.Minute)
	defer cancel()
	var pass []byte
	var err error
	if r.name != "backup" || !r.enabled("dry-run") {
		pass, err = readPassword(ctx, in)
		if err != nil {
			return err
		}
		defer clear(pass)
	}
	p := portableOperation{app: a, request: r}
	defer p.archive.clear()
	if r.name == "backup" {
		err = p.create(ctx, pass)
	} else {
		err = p.open(ctx, pass)
	}
	if err != nil {
		return err
	}
	p.result.Created = p.archive.header.Created
	if p.result.Action == "verified" && r.enabled("detail") {
		if err := p.result.inventory(p.archive); err != nil {
			return err
		}
	}
	return p.result.print(out, r.text("output"))
}

type portableOperation struct {
	app     application
	request installationRequest
	archive portableArchive
	result  portableReport
}

func (p *portableOperation) connect(ctx context.Context) (installationSession, *client.Client, error) {
	s, err := p.app.openInstallation(p.request)
	if err != nil {
		return s, nil, err
	}
	if s.profile.ServerURL == "" {
		return s, nil, installationProblem("Select an administrator profile.", "Pass --profile with the name of the installation.")
	}
	remote, err := s.profileClient(s.profile)
	if err != nil {
		return s, nil, err
	}
	if _, err = liveInstallationState(ctx, remote); err != nil {
		remote.Close()
		return s, nil, err
	}
	return s, remote, nil
}

func (p *portableOperation) create(ctx context.Context, pass []byte) error {
	s, remote, err := p.connect(ctx)
	if err != nil {
		return err
	}
	defer remote.Close()
	dry := p.request.enabled("dry-run")
	now := p.app.config.Time().UTC()
	p.archive.header = portableHeader{Format: portableFormat, Created: now, Only: p.request.text("only")}
	if p.archive.header.Only != "secrets" {
		if err = p.archive.captureIssues(ctx, remote); err != nil {
			return err
		}
	}
	if p.archive.header.Only != "issues" {
		if err = p.captureSecrets(ctx, s, remote); err != nil {
			return err
		}
	}
	p.result.Scope = p.archive.header.scope()
	p.result.Issues = p.archive.header.Issues
	p.result.Secrets = p.archive.header.Secrets
	p.result.Action = "preview"
	if dry {
		return nil
	}
	path := p.request.text("out")
	if path == "" {
		path = "oberth-portable-" + now.Format("20060102T150405Z") + "-" + rand.Text() + ".age"
	}
	p.result.Path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	data, err := p.archive.encode()
	if err != nil {
		return err
	}
	defer clear(data)
	p.result.Action = "saved"
	p.result.SHA256, err = installer.SavePortable(ctx, p.result.Path, pass, data)
	return err
}

func (p *portableOperation) open(ctx context.Context, pass []byte) error {
	r := p.request
	raw, digest, err := installer.OpenPortable(ctx, r.text("from"), pass, r.text("sha256"))
	if err != nil {
		return err
	}
	defer clear(raw)
	if err = p.archive.decode(raw); err != nil {
		return err
	}
	if err = p.archive.selectOnly(r.text("only")); err != nil {
		return err
	}
	p.result = portableReport{Action: "verified", Scope: p.archive.header.scope(), SHA256: digest, Issues: p.archive.header.Issues, Secrets: p.archive.header.Secrets, Origin: "unverified"}
	if r.text("sha256") != "" {
		p.result.Origin = "matched saved SHA-256"
	}
	if !r.enabled("yes") {
		return nil
	}
	_, remote, err := p.connect(ctx)
	if err != nil {
		return err
	}
	defer remote.Close()
	if err = p.archive.apply(ctx, remote); err != nil {
		return err
	}
	p.result.Action = "restored"
	return nil
}
