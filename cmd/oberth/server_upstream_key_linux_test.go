//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"golang.org/x/crypto/ssh"
)

func TestComposedSharedKeyChangeNamesRefusedForge(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	f.prepareCommit(t)
	cancel, done := f.run(t)
	defer cancel()
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	a := serverAdministration{f.owners}
	action := stateport.Action{Actor: "operator"}
	if err := f.owners.c.store.RegisterUpstream(t.Context(), action, stateport.Upstream{Name: "unchecked", Org: "uncheckedteam", Kind: "ssh", BaseURL: "ssh://" + f.forge.address + "/uncheckedteam", KeyName: "shared"}); err != nil {
		t.Fatal(err)
	}
	private, public := replacementUpstreamKey(t)
	original := f.forge.config.Load()
	denied := *original
	denied.NoClientAuth = false
	denied.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return nil, errors.New("key is not registered")
	}
	f.forge.config.Store(&denied)
	defer f.forge.config.Store(original)
	sessions := f.forge.sessions.Load()
	out, err := a.PersistKey(t.Context(), apicontract.UpstreamProvideKeyArgs{Name: "unchecked", PrivateKey: private, Shared: true})
	if err != nil || len(out.Upstreams) != 2 || f.forge.sessions.Load() <= sessions {
		t.Fatal("shared import did not probe the live forge", err)
	}
	probe := out.Upstreams[0]
	if probe.Name != "origin" || probe.DisplayReason != forgeKeyRefusedReason || !strings.Contains(strings.Join(probe.Context, "\n"), ssh.FingerprintSHA256(public)) || !strings.Contains(probe.Remedy, "Add this public key on 127.0.0.1") {
		t.Fatal("live SSH refusal lost its identity or forge remedy")
	}
	if out.Upstreams[1].DisplayReason != "No repository was checked." {
		t.Fatal("unchecked upstream claimed access")
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	assertNoUpstreamPrivateKey(t, private, string(encoded)+f.trace.String())
}
