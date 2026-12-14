package installer_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
)

func TestUpgradeChecksResolvedRuntimeImage(t *testing.T) {
	t.Parallel()
	for _, recovery := range []bool{false, true} {
		name := "ordinary"
		if recovery {
			name = "recovery"
		}
		for _, identity := range []string{"signed", "wrong", "missing", "config digest"} {
			t.Run(name+"/"+identity, func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) { upgradeRuntimeImage(t, recovery, identity) })
			})
		}
	}
}

func upgradeRuntimeImage(t *testing.T, recovery bool, identity string) {
	t.Helper()
	f, m := rolloutMaintenanceFixture(t)
	f.engine.Timeout = time.Second
	p, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Plan.Close()
	if recovery {
		f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return errors.New("interrupted") }
		if _, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil); err == nil {
			t.Fatal("fixture did not interrupt")
		}
	}
	useVerifiedReadyEndpoint(t, f)
	if recovery {
		p, err = m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{NoBackup: true})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Plan.Close()
	}
	setRuntimeImageStatus(t, f, identity)
	before := len(f.charts.Applies)
	_, err = m.Upgrade(t.Context(), p, p.Plan.Digest(), nil)
	state := readUpgradeRecord(t, f).State
	wantState := "pending"
	if identity == "signed" {
		wantState = "completed"
	}
	if (err == nil) != (identity == "signed") || state != wantState {
		t.Fatalf("wrong runtime decision: recovery=%v identity=%s state=%s error=%v", recovery, identity, state, err)
	}
	applies := 1
	if recovery {
		applies = 0
	}
	if len(f.charts.Applies) != before+applies {
		t.Fatal("unexpected chart apply count", len(f.charts.Applies)-before, applies)
	}
}

func setRuntimeImageStatus(t *testing.T, f fixture, identity string) {
	t.Helper()
	_, pod := imageEvidence(t, f)
	status := &pod.Status.ContainerStatuses[0]
	status.Image = "registry.example/oberth:" + f.release.Version()
	status.ImageID = pod.Spec.Containers[0].Image
	switch identity {
	case "wrong":
		status.ImageID = "registry.example/oberth@sha256:" + strings.Repeat("c", 64)
	case "missing":
		status.ImageID = ""
	case "config digest":
		status.ImageID = "containerd://sha256:" + strings.Repeat("b", 64)
	}
	if identity != "signed" {
		// A requested/display digest must not conceal missing or wrong runtime identity.
		status.Image = pod.Spec.Containers[0].Image
	}
	saveImagePod(t, f, pod)
}
