package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
)

func TestRV1ReadyCompletionRepairsRealGitHelper(t *testing.T) {
	f := signedMaintenanceFixture(t)
	auth := rotationAuthority(t, f)
	old := rotationCertificate(t, f.session.profile)
	app, _, _ := f.rollbackApplication(t)
	clients := helperClients(t, "bound", "completion")
	bindProfileHelper(t, app, clients["bound"])
	f.wireGitHelper(&app, clients["completion"])
	m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
	plan := planSignedFixture(t, &f)
	err := interruptAdminActivation(t, m, plan)
	if err == nil {
		t.Fatal("fixture did not interrupt")
	}
	current := rotationCertificate(t, rotationProfile(t, f))
	assertRotationAuthority(t, auth, old, current)
	complete := planSignedFixture(t, &f)
	if !strings.Contains(strings.Join(complete.Plan.Review(), "\n"), "complete the ready upgrade") {
		t.Fatal("fixture missed completion route")
	}
	if _, err = m.Upgrade(t.Context(), complete, complete.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	assertRotationAuthority(t, auth, old, current)
	helper := profileHelper(t, app)
	if helper.Identity != rotationProfile(t, f).AdminKey {
		t.Fatal("completed upgrade leaves on-disk Git helper pointing at the revoked old key")
	}
	assertHelperOnProfileKey(t, app, clients["completion"])
}

func TestReadyCompletionHelperFailureNamesRepair(t *testing.T) {
	t.Parallel()
	f := signedMaintenanceFixture(t)
	app, _, diagnostic := f.rollbackApplication(t)
	clients := helperClients(t, "bound", "repaired")
	bindProfileHelper(t, app, clients["bound"])
	old := installedProfile(t, app)
	app.executable = func() (string, error) { return "", errors.New("client path unavailable") }
	session := f.session
	session.app = app
	f.session.engine.GitHelper = session.repointGit
	m := installer.Maintenance{Engine: f.session.engine, Options: f.session.options}
	plan := planSignedFixture(t, &f)
	err := interruptAdminActivation(t, m, plan)
	if err == nil || diagnostic.Len() != 0 {
		t.Fatal("fixture did not stop before helper repair", err, diagnostic)
	}
	complete := planSignedFixture(t, &f)
	if _, err = m.Upgrade(t.Context(), complete, complete.Plan.Digest(), nil); err != nil {
		t.Fatal(err)
	}
	want := "Git helper not repaired.\nIn one checkout of this profile, run oberth repo add <forge URL>.\nEarlier credential files are kept in " + filepath.Dir(old.AdminKey) + ".\n"
	if diagnostic.String() != want {
		t.Fatal("completion did not name helper repair and retained files", diagnostic)
	}
	if profileHelper(t, app).Identity != old.AdminKey || !fileExists(old.AdminKey) || !fileExists(old.AdminCert) {
		t.Fatal("failed helper repair lost the files it still names")
	}
	f.wireGitHelper(&app, clients["repaired"])
	rerunSignedInstall(t, f, "v0.30.25", f.target)
	assertHelperOnProfileKey(t, app, clients["repaired"])
	if kept, err := installer.EarlierCredentials(installedProfile(t, app)); err != nil || len(kept) != 0 {
		t.Fatal("successful repair retained earlier files", kept, err)
	}
}

func interruptAdminActivation(t *testing.T, m installer.Maintenance, plan *installer.UpgradePlan) error {
	t.Helper()
	ready := m.Engine.CheckEndpoint
	defer func() { m.Engine.CheckEndpoint = ready }()
	m.Engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		if err := ready(ctx, p); err != nil {
			return err
		}
		return context.Canceled
	}
	_, err := m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	return err
}
