package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestUplinkAddBearerFileNeedsNoSSHOption(t *testing.T) {
	b := credentialBinding("uplink_add", "")
	handler := b.UplinkAdd.Handler.(*fake.Handler[apicontract.UplinkAddArgs, apicontract.Identity])
	app, _, diagnostic := fixture(t, b)
	path := filepath.Join(filepath.Dir(app.env("OBERTH_TOKEN_FILE")), "browser-bearer")
	if code := app.run(t.Context(), []string{"uplink", "add", "--scope", `["*"]`, "--identity", "browser", "--bearer-file", path}); code != 0 {
		t.Fatal("browser-only CLI refused", code, diagnostic.String())
	}
	args, _, calls := handler.Observed()
	if calls != 1 || args[0].SshPublicKey != "" || len(args[0].BearerDigest) != 64 {
		t.Fatal("browser registration has no private bearer", args, calls)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("browser bearer was not saved privately", info, err)
	}
}

func TestUplinkAddExistingBearerFileNamesConflict(t *testing.T) {
	b := credentialBinding("uplink_add", "")
	h := b.UplinkAdd.Handler.(*fake.Handler[apicontract.UplinkAddArgs, apicontract.Identity])
	app, _, diagnostic := fixture(t, b)
	path := filepath.Join(filepath.Dir(app.env("OBERTH_TOKEN_FILE")), "existing-bearer")
	if err := os.WriteFile(path, []byte("preserved fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := app.run(t.Context(), []string{"uplink", "add", "--scope", `["*"]`, "--identity", "browser", "--bearer-file", path}); code == 0 {
		t.Fatal("existing file accepted")
	}
	if !strings.Contains(diagnostic.String(), "Destination file already exists.") || !strings.Contains(diagnostic.String(), "Choose a new file path.") || strings.Contains(diagnostic.String(), "mode 700") {
		t.Fatal(diagnostic.String())
	}
	data, err := os.ReadFile(path)
	_, _, calls := h.Observed()
	if err != nil || string(data) != "preserved fixture" || calls != 0 {
		t.Fatal("existing credential changed or activated", err, calls)
	}
}
