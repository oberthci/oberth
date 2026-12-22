package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/testwait"
)

// Native curl/TLS I/O needs a live clock. The server is ready before pacing
// starts; assertions concern completion and the cause, not elapsed-time windows.
func TestCleanVerificationDownloadDeadline(t *testing.T) {
	for _, stalled := range []bool{false, true} {
		t.Run(strconv.FormatBool(stalled), func(t *testing.T) {
			checkDownloadDeadline(t, stalled)
		})
	}
}

func checkDownloadDeadline(t *testing.T, stalled bool) {
	t.Helper()
	const name = "oberth-linux-amd64"
	body := bytes.Repeat([]byte("x"), 10*1024*1024)
	files, public := signedDownloadFiles(t, map[string][]byte{name: body})
	env := cleanScriptEnvironment(t, files, public)
	var requests atomic.Int32
	configureDownloads(t, env, func(w http.ResponseWriter, r *http.Request) {
		file := strings.TrimPrefix(r.URL.Path, "/v1.2.3/")
		if file != name {
			_, _ = w.Write(files[file])
			return
		}
		requests.Add(1)
		servePacedDownload(w, r, body, stalled)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "bash", "../../hack/release.sh", "verify")
	command.Env = scriptEnv()
	for key, value := range env {
		command.Env = append(command.Env, key+"="+value)
	}
	output, err := command.CombinedOutput()
	if stalled {
		if err == nil || string(output) != "Release signature verified.\nRelease download timed out: "+name+"\n" {
			t.Fatalf("stall cause: %v %s", err, output)
		}
		if _, err := os.Stat(filepath.Join(env["RELEASE_SHARED"], "verified.json")); !os.IsNotExist(err) {
			t.Fatal("stall produced a receipt", err)
		}
	} else if err != nil {
		t.Fatalf("minimum-rate transfer failed: %v %s", err, output)
	}
	if requests.Load() != 1 {
		t.Fatalf("attempts=%d, want 1", requests.Load())
	}
}

func servePacedDownload(w http.ResponseWriter, r *http.Request, body []byte, stalled bool) {
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	if stalled {
		<-r.Context().Done()
		return
	}
	// 128 KiB/s: this 10 MiB file needs 80 seconds, exceeding the old 60 s.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for offset := 0; offset < len(body); offset += 131072 {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
		if _, err := w.Write(body[offset : offset+131072]); err != nil {
			return
		}
		w.(http.Flusher).Flush()
	}
}

func TestCleanVerificationDownloadBudgets(t *testing.T) {
	files, public := signedDownloadFiles(t, map[string][]byte{
		"oberth-linux-amd64": bytes.Repeat([]byte("x"), 131073),
	})
	env := cleanScriptEnvironment(t, files, public)
	// Standalone verification can lack a staged copy. Its byte cap still bounds time.
	if err := os.Remove(filepath.Join(env["RELEASE_DIR"], "oberth.tgz")); err != nil {
		t.Fatal(err)
	}
	configureDownloadOrigin(t, files, env, "")
	wrapper := filepath.Join(strings.Split(env["PATH"], ":")[0], "curl")
	script, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatal(err)
	}
	script = bytes.Replace(script, []byte("arguments = [address(value)"), []byte(`with open(os.environ["CURL_BUDGETS"], "a") as log:
    log.write(" ".join(sys.argv[1:]) + "\n")
arguments = [address(value)`), 1)
	if err := testwait.WriteExecutable(wrapper, script, 0700); err != nil {
		t.Fatal(err)
	}
	env["CURL_BUDGETS"] = filepath.Join(env["RELEASE_SHARED"], "budgets")
	if output, err := releaseScript(t, "verify", env); err != nil {
		t.Fatalf("verify: %v %s", err, output)
	}
	calls, err := os.ReadFile(env["CURL_BUDGETS"])
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if len(lines) != len(files) {
		t.Fatalf("got %d downloads, want %d", len(lines), len(files))
	}
	for _, line := range lines {
		checkDownloadBudget(t, line, files)
	}
}

func checkDownloadBudget(t *testing.T, line string, files map[string][]byte) {
	t.Helper()
	fields := strings.Fields(line)
	args := map[string]string{}
	for i := 0; i+1 < len(fields); i++ {
		args[fields[i]] = fields[i+1]
	}
	name := filepath.Base(fields[len(fields)-1])
	size := len(files[name])
	maximum := 512 << 20
	switch name {
	case "SHA256SUMS", signatureAsset, "release.json":
		maximum = 1 << 20
	case "oberth.tgz":
		maximum = 64 << 20
		size = maximum
	}
	if args["--max-filesize"] != strconv.Itoa(maximum) {
		t.Fatalf("wrong byte cap for %s: %s", name, line)
	}
	want := strconv.Itoa(30 + (size+131071)/131072)
	if args["--connect-timeout"] != "30" {
		t.Fatalf("missing 30-second connection budget: %s", line)
	}
	if args["--max-time"] != want || args["--speed-limit"] != "1" || args["--speed-time"] != "30" {
		t.Fatalf("wrong deadline/stall budget: %s; want max-time %s", line, want)
	}
}

func TestCleanVerificationTimeoutIsTerminal(t *testing.T) {
	env := releaseEnvironment(t)
	bin := t.TempDir()
	env["PATH"] = bin + ":" + os.Getenv("PATH")
	env["TIMEOUT_CALLS"] = filepath.Join(bin, "calls")
	writeFixtureCommand(t, filepath.Join(bin, "curl"), `printf call >> "$TIMEOUT_CALLS"
printf 'private response detail\n' >&2
exit 28
`)
	output, err := releaseScript(t, "verify", env)
	if err == nil || string(output) != "Release download timed out: SHA256SUMS\n" {
		t.Fatalf("timeout cause: %v %s", err, output)
	}
	calls, err := os.ReadFile(env["TIMEOUT_CALLS"])
	if err != nil || string(calls) != "call" {
		t.Fatalf("timeout repeated: %q %v", calls, err)
	}
}
