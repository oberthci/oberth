package main

import (
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/go-containerregistry/pkg/v1/empty"
)

func TestPublishedImageRetryKeepsVersionImmutable(t *testing.T) {
	var writes atomic.Int32
	server := registryKeyServer(t, "", &writes)
	host := strings.TrimPrefix(server.URL, "http://")
	login := registryKeyFixture(t, registryFixtureKey, host)
	root := t.TempDir()
	registryFixtureIndex(t, root, "image")
	target := host + "/team/image:v1.2.3"
	if err := run(t.Context(), []string{"registry-push", "--dir", login, "--layout", root + "/image.oci", "--target", target}); err != nil {
		t.Fatal(err)
	}
	before := writes.Load()
	if err := saveIndex(options{dir: root, version: "v1.2.3"}, "image", empty.Index); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "bash", "-c", imagePushCommand(root, "image", target))
	command.Dir = "../.."
	command.Env = append(os.Environ(), "DOCKER_CONFIG="+login)
	output, err := command.CombinedOutput()
	if err == nil || !strings.Contains(string(output), immutable.Error()) || writes.Load() != before {
		t.Fatal("printed retry did not refuse different version bytes")
	}
	if strings.Contains(string(output), "fixture-private-material") {
		t.Fatal("printed retry leaked credential material")
	}
}
