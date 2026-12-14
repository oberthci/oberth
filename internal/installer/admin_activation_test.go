package installer_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/installer"
	"golang.org/x/crypto/ssh"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktest "k8s.io/client-go/testing"
)

func TestAdministratorActivationFollowsReadinessBeforeCompletion(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := apply(t, f, prepare(t, f)).Profile
	repairs := 0
	f.engine.CheckEndpoint = func(_ context.Context, p installer.Profile) error {
		saved := savedRotationProfile(t, f)
		if !saved.BootstrapPending || saved.PreviousAdminKey != first.AdminKey || saved.AdminKey != p.AdminKey {
			t.Fatal("administrator switched before replacement readiness")
		}
		assertAdministratorFiles(t, first.AdminKey, p.AdminKey)
		return nil
	}
	f.engine.GitHelper = func(_ context.Context, p installer.Profile) ([]string, bool) {
		repairs++
		saved := savedRotationProfile(t, f)
		if saved.BootstrapPending || saved.PreviousAdminKey != "" || saved.AdminKey != p.AdminKey {
			t.Fatal("helper switched before active profile publication")
		}
		return nil, true
	}
	plan := prepare(t, f)
	stop := errors.New("interrupted after readiness")
	_, err := f.engine.Apply(t.Context(), plan, plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Endpoint {
			if repairs != 1 {
				t.Fatal("ready server left Git on the previous key")
			}
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || savedRotationProfile(t, f).BootstrapPending {
		t.Fatal("interrupted completion lost the activated profile", err)
	}
}

type administratorCut struct {
	name                                    string
	phase                                   installer.Phase
	secret, started, helperFailure, pending bool
}

func TestAdministratorInterruptionKeepsExactlyOneServerKey(t *testing.T) {
	t.Parallel()
	for _, cut := range []administratorCut{
		{name: "before files", phase: installer.Saving},
		{name: "before secret", secret: true, pending: true},
		{name: "after secret", phase: installer.Installing, pending: true},
		{name: "server started", started: true, pending: true},
		{name: "active profile", phase: installer.Endpoint, helperFailure: true},
		{name: "helper switched", phase: installer.Endpoint},
		{name: "completed", phase: installer.Installed},
	} {
		t.Run(cut.name, func(t *testing.T) {
			t.Parallel()
			interruptedAdministrator(t, cut)
		})
	}
}

func interruptedAdministrator(t *testing.T, cut administratorCut) {
	t.Helper()
	f := setup(t)
	first := apply(t, f, prepare(t, f)).Profile
	accepted := administratorPublic(t, first.AdminKey)
	stop := errors.New("handoff interrupted")
	resume := administratorCutHooks(f, cut, &accepted, stop)
	plan := prepare(t, f)
	_, err := f.engine.Apply(t.Context(), plan, plan.Digest(), func(phase installer.Phase) error {
		if phase == cut.phase {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatal("interruption did not reach its stage", err)
	}
	saved := savedRotationProfile(t, f)
	assertOneWorkingAdministrator(t, first.AdminKey, saved.AdminKey, accepted)
	if cut.pending && (!saved.BootstrapPending || saved.PreviousAdminKey != first.AdminKey) {
		t.Fatal("interruption lost the staged handoff")
	}
	resume()
	result := apply(t, f, prepare(t, f))
	if saved.BootstrapPending && result.Profile.AdminKey != saved.AdminKey {
		t.Fatal("resume discarded the durable staged key")
	}
}

func administratorCutHooks(f fixture, cut administratorCut, accepted *[]byte, stop error) func() {
	failPublication := cut.secret
	f.client.PrependReactor("update", "secrets", func(action ktest.Action) (bool, runtime.Object, error) {
		if action.(ktest.UpdateAction).GetObject().(*core.Secret).Name == "oberth-admin" && failPublication {
			return true, nil, stop
		}
		return false, nil, nil
	})
	f.engine.CheckEndpoint = func(ctx context.Context, p installer.Profile) error {
		secret, err := f.client.CoreV1().Secrets(p.Namespace).Get(ctx, "oberth-admin", meta.GetOptions{})
		if err != nil {
			return err
		}
		*accepted = bytes.Clone(secret.Data["push.pub"])
		if cut.started {
			return stop
		}
		return nil
	}
	f.engine.GitHelper = func(context.Context, installer.Profile) ([]string, bool) { return nil, !cut.helperFailure }
	return func() {
		failPublication = false
		f.engine.CheckEndpoint = func(context.Context, installer.Profile) error { return nil }
		f.engine.GitHelper = nil
	}
}

func TestInterruptedFreshActivationKeepsFirstRunGuidance(t *testing.T) {
	f := setup(t)
	plan := prepare(t, f)
	stop := errors.New("interrupted before install completion")
	_, err := f.engine.Apply(t.Context(), plan, plan.Digest(), func(phase installer.Phase) error {
		if phase == installer.Endpoint {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || savedRotationProfile(t, f).Ready {
		t.Fatal("an interrupted first install was marked completed", err)
	}
	result := apply(t, f, prepare(t, f))
	if result.Updated || result.Next != installer.FirstRunNext {
		t.Fatal("activation changed first-run guidance")
	}
}

func assertOneWorkingAdministrator(t *testing.T, previous, current string, accepted []byte) {
	t.Helper()
	paths := map[string]bool{previous: true, current: true}
	working := 0
	for path := range paths {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		}
		if bytes.Equal(administratorPublic(t, path), accepted) {
			working++
		}
	}
	if working != 1 {
		t.Fatal("interruption lost the only server-accepted private key", working)
	}
}

func assertAdministratorFiles(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("handoff lost a private key before readiness", err)
		}
	}
}

func administratorPublic(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return ssh.MarshalAuthorizedKey(signer.PublicKey())
}
