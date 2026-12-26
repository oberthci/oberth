package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCleanVerificationDoesNotRepeatTerminalFailures(t *testing.T) {
	for _, fault := range []string{"404", "oversized", "checksum"} {
		t.Run(fault, func(t *testing.T) {
			files, public := signedDownloads(t)
			env := cleanScriptEnvironment(t, files, public)
			var count atomic.Int32
			configureDownloads(t, env, func(w http.ResponseWriter, r *http.Request) {
				name := strings.TrimPrefix(r.URL.Path, "/v1.2.3/")
				if (fault == "checksum" && name == "oberth-linux-amd64") || (fault != "checksum" && name == "SHA256SUMS") {
					count.Add(1)
					switch fault {
					case "404":
						w.WriteHeader(404)
						return
					case "oversized":
						w.Header().Set("Content-Length", "1048577")
						return
					case "checksum":
						_, _ = w.Write([]byte("wrong bytes"))
						return
					}
				}
				_, _ = w.Write(files[name])
			})
			output, err := releaseScript(t, "verify", env)
			if err == nil {
				t.Fatalf("terminal failure accepted: %s", output)
			}
			if count.Load() != 1 {
				t.Fatalf("terminal %s requested %d times, want 1; %s", fault, count.Load(), output)
			}
		})
	}
}

func TestCleanVerificationStopsAfterThreeRetries(t *testing.T) {
	files, public := signedDownloads(t)
	env := cleanScriptEnvironment(t, files, public)
	var count atomic.Int32
	configureDownloads(t, env, func(w http.ResponseWriter, _ *http.Request) {
		count.Add(1)
		w.Header().Set("Retry-After", "86400")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	output, err := releaseScript(t, "verify", env)
	if err == nil || count.Load() != 4 {
		t.Fatalf("persistent transport failure: attempts=%d err=%v %s", count.Load(), err, output)
	}
	if _, err := os.Stat(filepath.Join(env["RELEASE_SHARED"], "verified.json")); !os.IsNotExist(err) {
		t.Fatal("failed download produced a receipt", err)
	}
}

func TestCleanVerificationRevalidatesCachedMiss(t *testing.T) {
	files, public := signedDownloads(t)
	env := cleanScriptEnvironment(t, files, public)
	configureDownloads(t, env, func(w http.ResponseWriter, r *http.Request) {
		// A shared cache looked up the version before the assets were public.
		if r.Header.Get("Cache-Control") != "no-cache" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/v1.2.3/")
		_, _ = w.Write(files[name])
	})
	if output, err := releaseScript(t, "verify", env); err != nil {
		t.Fatal("clean verification used a cached miss", err, string(output))
	}
	assertCleanDirectory(t, env)
}

func TestCleanVerificationReportsHTTPFailureWithoutRedirectURL(t *testing.T) {
	files, public := signedDownloads(t)
	env := cleanScriptEnvironment(t, files, public)
	configureDownloads(t, env, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.2.3/SHA256SUMS" {
			http.Redirect(w, r, "https://release-assets.githubusercontent.com/file?signature=private-value", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	output, err := releaseScript(t, "verify", env)
	message := string(output)
	if err == nil || !strings.Contains(message, "SHA256SUMS") || !strings.Contains(message, "HTTP 404") || !strings.Contains(message, "curl 22") || strings.Contains(message, "private-value") {
		t.Fatal("unexpected download diagnostic", err, message)
	}
	if _, err := os.Stat(filepath.Join(env["RELEASE_SHARED"], "verified.json")); !os.IsNotExist(err) {
		t.Fatal("failed download produced a receipt", err)
	}
}
