package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

const (
	registryKeyMissing refusal = "Registry key is missing."
	registryKeyInvalid refusal = "Registry key JSON is invalid."
	registryDenied     refusal = "Registry login or push was refused."
	registryDirectory  refusal = "Registry login directory refused."
)

type registryConfig struct {
	Auths map[string]authn.AuthConfig `json:"auths"`
}

func registryLogin(o options) error {
	if !filepath.IsAbs(o.dir) || !regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*(?::[0-9]{1,5})?$`).MatchString(o.registry) {
		return usage
	}
	raw, err := readRegistryKey(o.keyFile)
	if err != nil {
		return err
	}
	defer clear(raw)
	auth := base64.StdEncoding.EncodeToString(append([]byte("_json_key:"), raw...))
	body, err := json.Marshal(map[string]any{"auths": map[string]any{o.registry: map[string]string{"auth": auth}}})
	if err != nil {
		return registryDirectory
	}
	defer clear(body)
	if os.Mkdir(o.dir, 0700) != nil {
		return registryDirectory
	}
	if os.WriteFile(filepath.Join(o.dir, "config.json"), body, 0600) != nil {
		return registryDirectory
	}
	return nil
}

func readRegistryKey(file string) ([]byte, error) {
	key, err := os.Open(file)
	if err != nil {
		return nil, registryKeyMissing
	}
	defer func() { _ = key.Close() }()
	raw, err := io.ReadAll(io.LimitReader(key, 1<<20))
	if err != nil || len(raw) == 0 {
		return nil, registryKeyMissing
	}
	var account struct {
		Type  string `json:"type"`
		Email string `json:"client_email"`
		Key   string `json:"private_key"`
	}
	if len(raw) == 1<<20 || json.Unmarshal(raw, &account) != nil || account.Type != "service_account" || account.Email == "" || account.Key == "" {
		return nil, registryKeyInvalid
	}
	return raw, nil
}

func registryPush(ctx context.Context, o options) error {
	if !filepath.IsAbs(o.dir) || o.layout == "" {
		return usage
	}
	ref, err := name.NewTag(o.target, name.StrictValidation)
	if err != nil {
		return usage
	}
	auth, err := readRegistryLogin(o.dir, ref.RegistryStr())
	if err != nil {
		return err
	}
	image, err := registryImageIndex(o.layout)
	if err != nil {
		return inputs
	}
	return pushRegistryIndex(ctx, ref, image, auth)
}

func registryImageIndex(path string) (v1.ImageIndex, error) {
	wrapper, err := layout.ImageIndexFromPath(path)
	if err != nil {
		return nil, inputs
	}
	manifest, err := wrapper.IndexManifest()
	if err != nil || len(manifest.Manifests) != 1 || !manifest.Manifests[0].MediaType.IsIndex() {
		return nil, inputs
	}
	return wrapper.ImageIndex(manifest.Manifests[0].Digest)
}

func readRegistryLogin(dir, host string) (authn.Authenticator, error) {
	body, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, registryKeyMissing
	}
	defer clear(body)
	var config registryConfig
	if json.Unmarshal(body, &config) != nil {
		return nil, registryKeyInvalid
	}
	login, ok := config.Auths[host]
	if !ok || login.Auth == "" {
		return nil, registryKeyMissing
	}
	if login.Username != "_json_key" || login.Password == "" {
		return nil, registryKeyInvalid
	}
	return &authn.Basic{Username: "_json_key", Password: login.Password}, nil
}

func pushRegistryIndex(ctx context.Context, ref name.Tag, image v1.ImageIndex, auth authn.Authenticator) error {
	digest, err := image.Digest()
	if err != nil {
		return inputs
	}
	opts := []remote.Option{remote.WithContext(ctx), remote.WithAuth(auth), remote.WithTransport(newRegistryTransport(remote.DefaultTransport))}
	current, err := remote.Head(ref, opts...)
	if err == nil {
		if current.Digest != digest {
			return immutable
		}
		return nil
	}
	var failure *transport.Error
	if !errors.As(err, &failure) || failure.StatusCode != http.StatusNotFound {
		return registryDenied
	}
	// The owner's immutable-tag policy prevents a concurrent overwrite.
	if remote.WriteIndex(ref, image, opts...) != nil {
		return registryDenied
	}
	return nil
}
