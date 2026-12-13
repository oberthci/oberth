package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

const registryFixtureKey = `{"type":"service_account","client_email":"writer@example.invalid","private_key":"fixture-private-material"}`

func TestRegistryKeyLoginAndImmutablePush(t *testing.T) {
	var writes atomic.Int32
	server := registryKeyServer(t, "", &writes)
	host := strings.TrimPrefix(server.URL, "http://")
	dir := registryKeyFixture(t, registryFixtureKey, host)
	root := t.TempDir()
	original := registryFixtureIndex(t, root, "image")
	source := filepath.Join(root, "image.oci")
	args := []string{"registry-push", "--dir", dir, "--layout", source, "--target", host + "/team/image:v1.2.3"}
	if err := run(t.Context(), args); err != nil {
		t.Fatal("key login/push failed", err)
	}
	before := writes.Load()
	if err := run(t.Context(), args); err != nil || writes.Load() != before {
		t.Fatal("identical tag was not a read-only success", err)
	}
	if err := saveIndex(options{dir: root, version: "v1.2.3"}, "image", empty.Index); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), args); err == nil || writes.Load() != before {
		t.Fatal("different digest overwrote an existing version", err)
	}
	tag, err := name.NewTag(host + "/team/image:v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	got, err := remote.Head(tag, remote.WithAuth(authn.FromConfig(authn.AuthConfig{Username: "_json_key", Password: registryFixtureKey})))
	want, _ := original.Digest()
	if err != nil || got.Digest != want {
		t.Fatal("refusal changed existing image", err)
	}
}

func registryKeyFixture(t *testing.T, key, host string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "key.json")
	writePrivateFixture(t, file, key)
	dir := filepath.Join(t.TempDir(), "login")
	if err := run(t.Context(), []string{"registry-login", "--key-file", file, "--dir", dir, "--registry", host}); err != nil {
		t.Fatal("stored JSON key was refused", err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(cfg.Auths[host].Auth)
	if err != nil || string(decoded) != "_json_key:"+key {
		t.Fatal("Docker login differs")
	}
	info, err := os.Stat(filepath.Join(dir, "config.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("Docker login is not private", err)
	}
	return dir
}

func TestRegistryKeyRefusalsNeverEchoMaterial(t *testing.T) {
	for _, key := range []string{"", `{fixture-private-material`, `null`, `{}`, `{"type":"other","private_key":"fixture-private-material","client_email":"writer@example.invalid"}`} {
		t.Run("invalid-key", func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "key")
			if key != "" {
				writePrivateFixture(t, file, key)
			}
			dir := filepath.Join(t.TempDir(), "login")
			err := run(t.Context(), []string{"registry-login", "--key-file", file, "--dir", dir, "--registry", "registry.invalid"})
			if err == nil || strings.Contains(err.Error(), "fixture-private-material") {
				t.Fatal("invalid key was accepted or leaked")
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("refusal wrote a login")
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(registryFixtureKey))
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	dir := registryKeyFixture(t, registryFixtureKey, host)
	root := t.TempDir()
	registryFixtureIndex(t, root, "image")
	source := filepath.Join(root, "image.oci")
	err := run(t.Context(), []string{"registry-push", "--dir", dir, "--layout", source, "--target", host + "/team/image:v1.2.3"})
	if err == nil || strings.Contains(err.Error(), "fixture-private-material") {
		t.Fatal("registry refusal was accepted or leaked")
	}
}

func registryKeyServer(t *testing.T, mode string, writes *atomic.Int32) *httptest.Server {
	t.Helper()
	store := registry.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if mode == "refused" || !ok || u != "_json_key" || p != registryFixtureKey {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(registryFixtureKey))
			return
		}
		if mode == "push-refused" && r.Method == http.MethodPut {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(registryFixtureKey))
			return
		}
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/manifests/v1.2.3") {
			writes.Add(1)
		}
		store.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func registryFixtureIndex(t *testing.T, dir, image string) v1.ImageIndex {
	t.Helper()
	index := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: empty.Image})
	if err := saveIndex(options{dir: dir, version: "v1.2.3"}, image, index); err != nil {
		t.Fatal(err)
	}
	return index
}
