package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/client"
)

func linkedProfileHome(t *testing.T, missing bool) (string, string, func(string) string) {
	t.Helper()
	home, target := t.TempDir(), t.TempDir()
	if err := os.Symlink(target, filepath.Join(home, ".config")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0700); err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	xdg := ""
	if missing {
		xdg = filepath.Join(home, ".config", "not", "created")
		physical = filepath.Join(physical, "not", "created")
	}
	env := func(key string) string {
		if key == "XDG_CONFIG_HOME" {
			return xdg
		}
		if key == "OBERTH_PROFILE" {
			return "chosen"
		}
		return ""
	}
	return home, filepath.Join(physical, "oberth"), env
}

func TestLinkedConfigurationInstallAndStatus(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "home", true: "missing-xdg"}[missing], func(t *testing.T) {
			home, want, env := linkedProfileHome(t, missing)
			a, charts, diagnostic := freshBaseApplicationWithHome(t, home, env)
			if code := a.processEntry(t.Context(), append([]string{"oberth"}, freshBaseArguments("apply")...)); code != 0 || len(charts.Applies) != 1 {
				t.Fatal("linked install failed", code, diagnostic.String())
			}
			assertPublishedInstallation(t, want)
			// The in-memory API fixture authenticates a bearer rather than TLS.
			if err := client.WritePrivate(filepath.Join(want, "chosen", "token"), []byte("valid")); err != nil {
				t.Fatal(err)
			}
			if code := a.processEntry(t.Context(), []string{"oberth", "system", "status"}); code != 0 {
				t.Fatal("installed profile refused by status", code, diagnostic.String())
			}
			for _, command := range []string{"upgrade", "rollback"} {
				base, err := profileBase(env, func() (string, error) { return home, nil })
				a.base = base
				request, parseErr := installationChoicesFor(t, command, "--profile=chosen")
				_, openErr := a.openInstallation(request)
				if err != nil || parseErr != nil || openErr != nil {
					t.Fatal(command, err, parseErr, openErr)
				}
			}
		})
	}
}

func TestLinkedConfigurationReadsEarlierInstallation(t *testing.T) {
	home, want, env := linkedProfileHome(t, false)
	t.Setenv("HOME", home)
	dir := filepath.Join(want, "chosen")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(client.Profile{ServerURL: "https://example.invalid", AdminKey: filepath.Join(dir, "admin.key"), AdminCert: filepath.Join(dir, "admin.crt"), CAFile: filepath.Join(dir, "ca.crt")})
	if err := os.WriteFile(filepath.Join(dir, "installation.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	base, err := profileBase(env, func() (string, error) { return home, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = client.SelectedProfile(base, "chosen"); err != nil {
		t.Fatal("earlier resolved metadata refused", err)
	}
}

func TestLinkedConfigurationStatus(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "home", true: "missing-xdg"}[missing], func(t *testing.T) {
			home, want, env := linkedProfileHome(t, missing)
			physicalEnv := func(key string) string {
				if key == "XDG_CONFIG_HOME" {
					return filepath.Dir(want)
				}
				return env(key)
			}
			a, _, diagnostic := freshBaseApplicationWithHome(t, home, physicalEnv)
			if code := a.run(t.Context(), freshBaseArguments("apply")); code != 0 {
				t.Fatal("physical fixture install failed", code, diagnostic.String())
			}
			if err := client.WritePrivate(filepath.Join(want, "chosen", "token"), []byte("valid")); err != nil {
				t.Fatal(err)
			}
			a.env = env
			if code := a.processEntry(t.Context(), []string{"oberth", "system", "status"}); code != 0 {
				t.Fatal("status refused existing installation", code, diagnostic.String())
			}
		})
	}
}

func TestLinkedConfigurationKeepsLeafRefusals(t *testing.T) {
	for _, leaf := range []string{"base", "profile", "file"} {
		for _, unsafe := range []string{"link", "writable"} {
			t.Run(leaf+"/"+unsafe, func(t *testing.T) {
				checkLinkedConfigurationLeafRefusal(t, leaf, unsafe)
			})
		}
	}
}

func checkLinkedConfigurationLeafRefusal(t *testing.T, leaf, unsafe string) {
	t.Helper()
	home, want, env := linkedProfileHome(t, false)
	dir := filepath.Join(want, "chosen")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "installation.json")
	if err := os.WriteFile(path, []byte(`{"server_url":"https://example.invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	switch leaf {
	case "base":
		path = want
	case "profile":
		path = dir
	}
	if unsafe == "link" {
		if err := os.Rename(path, path+"-target"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path+"-target", path); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Chmod(path, 0777); err != nil {
		t.Fatal(err)
	}
	base, err := profileBase(env, func() (string, error) { return home, nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = client.SelectedProfile(base, "chosen"); err == nil {
		t.Fatal("unsafe profile accepted", leaf, unsafe)
	}
}

func TestLinkedConfigurationJoin(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "home", true: "missing-xdg"}[missing], func(t *testing.T) {
			s := newJoinScenario(t, "install")
			home, want, env := linkedProfileHome(t, missing)
			t.Setenv("HOME", home)
			s.app.env = env
			if code := s.app.processEntry(t.Context(), []string{"oberth", "join", s.invitation}); code != 0 {
				t.Fatal("linked join failed", code, s.diagnostic.String())
			}
			p, _, err := client.SelectedProfile(want, "chosen")
			if err != nil || !p.Uplink || filepath.Dir(p.KnownHosts) != filepath.Join(want, "chosen") {
				t.Fatal("join published a different profile path", err)
			}
		})
	}
}
