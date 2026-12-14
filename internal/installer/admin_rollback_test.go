package installer_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/clientcert"
	"github.com/oberthci/oberth/internal/installer"
	"golang.org/x/crypto/ssh"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestRollbackCompletesAdministratorHandoffBeforeChartChange(t *testing.T) {
	t.Parallel()
	for _, publication := range []bool{false, true} {
		t.Run(map[bool]string{false: "before chart", true: "secret publication"}[publication], func(t *testing.T) {
			t.Parallel()
			rollbackAdministratorHandoff(t, publication)
		})
	}
}

func rollbackAdministratorHandoff(t *testing.T, publication bool) {
	t.Helper()
	f, m := maintenanceFixture(t)
	first := savedRotationProfile(t, f)
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	fail := publication
	f.client.PrependReactor("update", "secrets", func(a ktest.Action) (bool, runtime.Object, error) {
		if fail && a.(ktest.UpdateAction).GetObject().(*core.Secret).Name == "oberth-admin" {
			return true, nil, errors.New("publication interrupted")
		}
		return false, nil, nil
	})
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Installing {
			return errors.New("chart not applied")
		}
		return nil
	})
	if err == nil {
		t.Fatal("upgrade did not stop before chart application")
	}
	pending := savedRotationProfile(t, f)
	if pending.AdminKey == first.AdminKey {
		t.Fatal("fixture did not stage replacement authority")
	}
	fail = false
	f.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		assertAdministratorProfileSecret(ctx, t, f, p)
		return nil
	}
	applies := len(f.charts.Applies)
	if err = m.Rollback(t.Context()); err != nil {
		t.Fatal("rollback could not finish the staged handoff", err)
	}
	review, err := m.RollbackReview()
	if err != nil || !strings.Contains(strings.Join(review, "\n"), "Use the verified upgrade CLI with the current profile; preserve oberth-admin.") {
		t.Fatal("rollback review omits the profile and public-key custody", err)
	}
	assertRollbackAdministratorState(t, f, pending, applies)
}

func assertRollbackAdministratorState(t *testing.T, f fixture, pending installer.Profile, applies int) {
	t.Helper()
	after := savedRotationProfile(t, f)
	if after.AdminKey != pending.AdminKey || after.BootstrapPending || after.PreviousAdminKey != "" || len(f.charts.Applies) != applies+1 {
		t.Fatal("rollback lost current authority or failed to restart the source server")
	}
}

func assertAdministratorProfileSecret(ctx context.Context, t *testing.T, f fixture, p installer.Profile) {
	t.Helper()
	raw, err := os.ReadFile(p.AdminCert)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := clientcert.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ssh.NewPublicKey(cert.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := f.client.CoreV1().Secrets(p.Namespace).Get(ctx, "oberth-admin", meta.GetOptions{})
	if err != nil || !bytes.Equal(ssh.MarshalAuthorizedKey(public), secret.Data["admin.pub"]) || !bytes.Equal(secret.Data["admin.pub"], secret.Data["push.pub"]) {
		t.Fatal("restored server cannot accept the current profile", err)
	}
}
