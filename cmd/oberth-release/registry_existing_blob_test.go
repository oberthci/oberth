package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func TestRegistryReusesLargeExistingBlob(t *testing.T) {
	server := httptest.NewServer(registry.New())
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	original, err := random.Image(2<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	index := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: original})
	first, _ := name.NewTag(host + "/team/image:v1.2.3")
	if err := pushRegistryIndex(t.Context(), first, index, authn.Anonymous); err != nil {
		t.Fatal("first large push", err)
	}
	cfg, err := original.ConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Config.Env = append(cfg.Config.Env, "DELTA_RELEASE=next")
	nextImage, err := mutate.Config(original, cfg.Config)
	if err != nil {
		t.Fatal(err)
	}
	nextIndex := mutate.AppendManifests(empty.Index, mutate.IndexAddendum{Add: nextImage})
	second, _ := name.NewTag(host + "/team/image:v1.2.4")
	if err := pushRegistryIndex(t.Context(), second, nextIndex, authn.Anonymous); err != nil {
		t.Fatalf("new release reusing a >1 MiB blob was refused: %v", err)
	}
	if _, err := remote.Head(second); err != nil {
		t.Fatal("new release was not published", err)
	}
}
