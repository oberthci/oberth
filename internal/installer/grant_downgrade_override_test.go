package installer_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/installer"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func shortUnreadableServerProbe(t *testing.T, m *installer.Maintenance) {
	t.Helper()
	production := installer.UnreadableServerProbeForTest()
	if production[1]+production[2] < 30*time.Second || production[0] != 0 {
		t.Fatal("bypass probe no longer spans 30 seconds", production)
	}
	m.ShortenUnreadableServerProbeForTest([3]time.Duration{0, time.Millisecond, time.Millisecond})
}

func TestRollbackGrantOverrideRequiresUnreadableServer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ mode, code string }{
		{"offline", ""}, {"timeout", "authority-read"}, {"readable", "authority-override"}, {"delegations", "authority-override"},
		{"forbidden", "authority-read"}, {"bad-reply", "authority-read"}, {"no-warning", "wiring"},
		{"back-online", "authority-override"}, {"metadata-readable", "authority-override"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			f, m := grantRollbackFixture(t, "v0.30.28")
			m.ForceDowngradeWithoutGrantCheck = true
			shortUnreadableServerProbe(t, &m)
			reads := 0
			m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) {
				reads++
				return overrideGrantFacts(tc.mode, reads)
			}
			m.LiveState = func(context.Context) (stateport.Options, error) {
				return overrideLiveState(tc.mode, m.Options)
			}
			var warning string
			if tc.mode != "no-warning" {
				m.DowngradeWarning = func(message string) error { warning = message; return nil }
			}
			if tc.code != "" {
				assertRollbackGrantRefusal(t, f, m, tc.code)
				return
			}
			if err := m.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.charts.History.Latest.Version != "v0.30.26" || reads != 2 {
				t.Fatal("offline override did not complete rollback", reads)
			}
			assertGrantRecoverySteps(t, warning)
		})
	}
}

func offlineGrantServer() error {
	return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
}

func overrideGrantFacts(mode string, reads int) ([]stateport.GrantChange, error) {
	switch mode {
	case "timeout":
		return nil, context.DeadlineExceeded
	case "readable":
		return nil, nil
	case "delegations":
		return []stateport.GrantChange{{Kind: stateport.GrantReleaseRerun, Repository: "origin/team/app", Path: "bot"}}, nil
	case "forbidden":
		return nil, publicerr.New(publicerr.Forbidden, "Denied.", "Use an administrator profile.", nil)
	case "bad-reply":
		return nil, errors.New("malformed reply")
	case "back-online":
		if reads > 1 {
			return nil, nil
		}
	}
	return nil, offlineGrantServer()
}

func assertGrantRecoverySteps(t *testing.T, warning string) {
	t.Helper()
	for _, text := range []string{"v0.30.28-or-newer client and server", "oberth access list --kind release-rerun --json", "oberth access list --kind release-identity --json", "oberth access revoke --kind release-rerun --repo '<repo>' --identity '<path>'", "oberth access revoke --kind release-identity --repo '<repo>' --identity '<path>'"} {
		if !strings.Contains(warning, text) {
			t.Fatal("missing recovery step", text, warning)
		}
	}
}

func TestGrantOverrideRefusesUnnecessaryDowngrade(t *testing.T) {
	f, m := grantRollbackFixture(t, "v0.30.27")
	m.ForceDowngradeWithoutGrantCheck = true
	assertRollbackGrantRefusal(t, f, m, "authority-override-unused")
}

func TestGrantOverrideRequiresRecoveryOutput(t *testing.T) {
	_, m := grantRollbackFixture(t, "v0.30.28")
	m.ForceDowngradeWithoutGrantCheck = true
	shortUnreadableServerProbe(t, &m)
	m.AuthorityGrants = func(context.Context) ([]stateport.GrantChange, error) { return nil, offlineGrantServer() }
	m.LiveState = func(context.Context) (stateport.Options, error) { return stateport.Options{}, offlineGrantServer() }
	m.DowngradeWarning = func(string) error { return errors.New("output unavailable") }
	if err := m.Rollback(t.Context()); err == nil || !strings.Contains(err.Error(), "output unavailable") {
		t.Fatal("bypassed without printing recovery", err)
	}
}

func overrideLiveState(mode string, options stateport.Options) (stateport.Options, error) {
	switch mode {
	case "metadata-readable":
		return options, nil
	case "timeout":
		return stateport.Options{}, context.DeadlineExceeded
	default:
		return stateport.Options{}, offlineGrantServer()
	}
}
