package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/gitssh"
	"github.com/oberthci/oberth/internal/publicerr"
	"golang.org/x/crypto/ssh"
)

func TestUpstreamSharedKeyStalledForgeDoesNotStarveOtherProbes(t *testing.T) {
	t.Parallel()
	for _, stalled := range [][]string{{"a"}, {"a", "b", "c"}, {"c"}} {
		t.Run(strings.Join(stalled, ","), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkStalledSharedKeyProbes(t, stalled) })
		})
	}
}

func checkStalledSharedKeyProbes(t *testing.T, stalled []string) {
	t.Helper()
	a := upstreamKeyAdministration(t, "a", "b", "c")
	prepareUpstreamKeyProbes(t, a, []string{"a", "b", "c"})
	private, public := replacementUpstreamKey(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var checked []string
	a.owner.checks = &app.Checks{Deadline: context.WithTimeout, Git: keyProbeGit{read: func(probe context.Context, repo, _ string) (gitport.Ref, error) {
		name, _, _ := strings.Cut(repo, "/")
		checked = append(checked, name)
		if slices.Contains(stalled, name) {
			<-probe.Done()
			return gitport.Ref{}, probe.Err()
		}
		if name == "b" {
			return gitport.Ref{}, errors.New(gitssh.ReasonIdentityRefused)
		}
		return gitport.Ref{}, nil
	}}}
	out, err := a.PersistKey(ctx, apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: private, Shared: true})
	if err != nil {
		t.Fatal("import failed before probe accounting", err)
	}
	assertUpstreamKeyPersisted(t, a, "shared", private)
	if !slices.Equal(checked, []string{"a", "b", "c"}) || len(out.Upstreams) != 3 {
		t.Fatal("stalled forge starved other shared identity probes", checked)
	}
	if ctx.Err() != nil {
		t.Fatal("shared identity probes consumed the reply budget")
	}
	assertCompletedKeyProbes(t, out.Upstreams, stalled, public)
	assertUpstreamKeyResultPrivate(t, a, private, out)
}

func assertCompletedKeyProbes(t *testing.T, probes []apicontract.Upstream, stalled []string, public ssh.PublicKey) {
	t.Helper()
	for i, probe := range probes {
		if probe.Name != []string{"a", "b", "c"}[i] {
			t.Fatal("probe results lost upstream ordering")
		}
		if slices.Contains(stalled, probe.Name) {
			assertIncompleteKeyProbe(t, probe, "Upstream probe timed out.")
		} else if probe.Name == "b" {
			assertRefusedUpstreamKey(t, probe, public)
		} else if probe.Pending == nil || *probe.Pending || probe.DisplayReason != "Repository is readable." {
			t.Fatal("readable forge did not report its own result")
		}
	}
}

func TestUpstreamSharedKeyCanceledProbeReportsUncheckedRemainder(t *testing.T) {
	a := upstreamKeyAdministration(t, "a", "b", "c")
	prepareUpstreamKeyProbes(t, a, []string{"a", "b", "c"})
	private, _ := replacementUpstreamKey(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var checked []string
	a.owner.checks = &app.Checks{Deadline: context.WithTimeout, Git: keyProbeGit{read: func(probe context.Context, repo, _ string) (gitport.Ref, error) {
		name, _, _ := strings.Cut(repo, "/")
		checked = append(checked, name)
		cancel()
		return gitport.Ref{}, probe.Err()
	}}}
	out, err := a.PersistKey(ctx, apicontract.UpstreamProvideKeyArgs{Name: "a", PrivateKey: private, Shared: true})
	if err != nil || !slices.Equal(checked, []string{"a"}) || len(out.Upstreams) != 3 {
		t.Fatal("canceled import lost affected upstream accounting", checked, err)
	}
	assertUpstreamKeyPersisted(t, a, "shared", private)
	for i, probe := range out.Upstreams {
		want := "Upstream was not checked."
		if i == 0 {
			want = "Upstream probe canceled."
		}
		if probe.Name != []string{"a", "b", "c"}[i] {
			t.Fatal("canceled probe lost upstream ordering")
		}
		assertIncompleteKeyProbe(t, probe, want)
	}
	assertUpstreamKeyResultPrivate(t, a, private, out)
}

func assertIncompleteKeyProbe(t *testing.T, probe apicontract.Upstream, reason string) {
	t.Helper()
	if probe.Pending == nil || !*probe.Pending || probe.DisplayReason != reason || probe.Remedy != "Probe this upstream again to verify the imported key." || len(probe.Context) != 0 {
		t.Fatal("incomplete probe was reported as a forge or identity failure", probe.Name, probe.DisplayReason)
	}
	if publicerr.CheckMessage(probe.DisplayReason, 40) != nil || publicerr.CheckMessage(probe.Remedy, 120) != nil {
		t.Fatal("unbounded incomplete-probe diagnostic")
	}
}
