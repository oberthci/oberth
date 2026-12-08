package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleasedCleanVerificationMissingImageGuidance(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(registry.Close)
	repository := strings.TrimPrefix(registry.URL, "http://")
	chart, err := archive(map[string][]byte{
		"oberth/Chart.yaml":  []byte("apiVersion: v2\nname: oberth\nversion: 1.2.3\nappVersion: v1.2.3\n"),
		"oberth/values.yaml": fmt.Appendf(nil, "imageRepository: %s/server\nsourcePluginImageRepository: %s/source\nimageDigest: sha256:%s\nsourcePluginImageDigest: sha256:%s\n", repository, repository, strings.Repeat("b", 64), strings.Repeat("c", 64)),
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	chart, err = compressed(chart)
	if err != nil {
		t.Fatal(err)
	}
	files, public := signedDownloadFiles(t, map[string][]byte{"oberth.tgz": chart})
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	receipt := filepath.Join(t.TempDir(), "receipt")
	command := exec.CommandContext(t.Context(), compiledReleaseTool(t, public), "verify", "--dir", dir, "--version", "v1.2.3", "--receipt", receipt)
	output, err := command.CombinedOutput()
	want := "Release image is not published.\nPush the image from the original build directory, then retry verification.\nDetail: Image: " + repository + "/server@sha256:" + strings.Repeat("b", 64) + "\n"
	if err == nil || string(output) != want {
		t.Fatalf("clean verification lost released missing-image diagnosis: %v\n%s", err, output)
	}
	if _, err := os.Stat(receipt); !os.IsNotExist(err) {
		t.Fatal("missing image wrote a verification receipt", err)
	}
}
