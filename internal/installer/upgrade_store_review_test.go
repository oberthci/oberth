package installer_test

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/secretstore"
	storefake "github.com/oberthci/oberth/internal/secretstore/fake"
	"k8s.io/utils/clock"
)

// An ordinary upgrade whose store the apply would refuse is refused in its
// review, before any change, for the same and for a new version.
func TestSealedStoreRefusesOrdinaryUpgradeInReview(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"", "v0.30.25"} {
		t.Run("version "+version, func(t *testing.T) {
			t.Parallel()
			f, m := maintenanceFixture(t)
			target := f.release
			if version != "" {
				target = loadFixture(t, releaseFor(t, version, 1))
			}
			sealStore(t, f)
			before, history, applies := directoryBytes(t, f.dir), f.charts.History, len(f.charts.Applies)
			_, err := m.PlanUpgrade(t.Context(), target, f.choices, installer.UpgradeOptions{})
			assertStoreSealed(t, err)
			if !reflect.DeepEqual(before, directoryBytes(t, f.dir)) || !reflect.DeepEqual(history, f.charts.History) || len(f.charts.Applies) != applies {
				t.Fatal("refused review changed the installation")
			}
		})
	}
}

// A store Pod that never becomes Ready is left to the apply: the review returns
// within its bound and goes on, saying nothing about the store.
func TestUnreadableStoreLeavesOrdinaryUpgradeToTheApply(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		f, m := maintenanceFixture(t)
		f.engine.OpenStore = nil
		timeline := clock.RealClock{}
		started := timeline.Now()
		// The caller's deadline is three times the store bound; the review must end first.
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		plan, err := m.PlanUpgrade(ctx, f.release, f.choices, installer.UpgradeOptions{})
		if ctx.Err() != nil {
			t.Fatal("review waited for the store until its caller's deadline")
		}
		if err != nil {
			t.Fatal("review refused a store it could not read", err)
		}
		text := strings.Join(plan.Plan.Review(), "\n")
		if !strings.Contains(text, "Full backup: unverified;") && !strings.Contains(text, "Full backup: unavailable;") {
			t.Fatal("unreadable store was advertised as ready for backup", plan.Plan.Review())
		}
		plan.Plan.Close()
		// The backup review retains its production ten-second bound.
		if elapsed := timeline.Since(started); elapsed != 10*time.Second {
			t.Fatal("store review changed its production bounds", elapsed)
		}
	})
}

// Without the bundled store there is no store step, so nothing is checked.
func TestExternalStoreUpgradeReviewOpensNoStore(t *testing.T) {
	t.Parallel()
	f := setup(t)
	external := false
	f.choices.Store = &external
	f.choices.StoreAddress = "https://external.oberth.svc"
	apply(t, f, prepare(t, f))
	f.charts.History.Deployed.Version = "v0.30.21"
	f.charts.History.Latest = f.charts.History.Deployed
	setInstalledMetadata(t, f, "local", 1)
	source, options := backupFixture(t)
	m := installer.Maintenance{Engine: f.engine, Source: source, Options: options, ReleaseFiles: func(ctx context.Context, version string) (fs.FS, error) {
		return releaseFor(t, version, 1).files, ctx.Err()
	}, ActiveRuns: func(context.Context, string) (int, error) { return 0, nil }}
	f.engine.OpenStore = func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
		return nil, nil, errors.New("external installation opened the bundled store")
	}
	plan, err := m.PlanUpgrade(t.Context(), loadFixture(t, releaseFixture(t)), f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(plan.Plan.Review(), "\n"), "Full backup: external store data is operator-owned.") {
		t.Fatal("external store recovery ownership was omitted", plan.Plan.Review())
	}
	plan.Plan.Close()
}

func sealStore(t *testing.T, f fixture) {
	t.Helper()
	sealed := &storefake.Store{Initialized: true}
	client, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: sealed})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	cfg := secretstore.Config{Mount: "oberth", AuthMount: "kubernetes", WriterRole: "oberth-writer", StepRole: "oberth-step", ServerNamespace: "oberth", PipelineNamespace: "oberth-runs", ServerAccount: "oberth", Audience: "oberth-store"}
	if err = client.Setup(t.Context(), []byte("operator"), cfg); err != nil {
		t.Fatal(err)
	}
	sealed.Sealed = true
	f.engine.OpenStore = func(context.Context, secretstore.Config) (*secretstore.Client, func(), error) {
		c, err := secretstore.New(secretstore.Connection{URL: "https://store.oberth.svc", Transport: sealed})
		return c, func() {}, err
	}
}

func TestUpgradeStoreRestartExplainsUnsealAndResumes(t *testing.T) {
	t.Parallel()
	f, m := maintenanceFixture(t)
	plan, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Plan.Close()
	if !strings.Contains(strings.Join(plan.Plan.Review(), "\n"), "run oberth unseal, then repeat oberth upgrade") {
		t.Fatal("upgrade review omits store restart recovery", plan.Plan.Review())
	}
	sealStore(t, f)
	_, err = m.Upgrade(t.Context(), plan, plan.Plan.Digest(), nil)
	var refusal *installer.Problem
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Detail, "oberth unseal") || readUpgradeRecord(t, f).State != "pending" {
		t.Fatal("store restart loses unseal guidance or recovery record", err)
	}
	if _, err = f.engine.Unseal(t.Context()); err != nil {
		t.Fatal(err)
	}
	resumed, err := m.PlanUpgrade(t.Context(), f.release, f.choices, installer.UpgradeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Plan.Close()
	if _, err = m.Upgrade(t.Context(), resumed, resumed.Plan.Digest(), nil); err != nil {
		t.Fatal("unsealed upgrade did not resume", err)
	}
}
