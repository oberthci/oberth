package main

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestUplinkCSRFormsReachHandler(t *testing.T) {
	_, csr := renewalKey(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "public request.csr")
	if err := os.WriteFile(path, csr, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "--help"), csr, 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"separate-pem", []string{"--csr", string(csr)}},
		{"equals-pem", []string{"--csr=" + string(csr)}},
		{"separate-file", []string{"--csr-file", path}},
		{"equals-file", []string{"--csr-file=" + path}},
		{"flag-like-file", []string{"--csr-file", "--help"}},
		{"stdin-and-pem", []string{"-", "--csr", string(csr)}},
		{"stdin-and-file", []string{"-", "--csr-file", path}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := fake.Bindings()
			h := &fake.Handler[apicontract.UplinkAddArgs, apicontract.Identity]{}
			b.UplinkAdd.Handler = h
			app, _, diagnostic := fixture(t, b)
			app.in = strings.NewReader(`{"identity":"agent","scope":["source"],"ssh_public_key":"public"}`)
			args := []string{"uplink", "add"}
			if tc.flags[0] != "-" {
				args = append(args, "--identity", "agent", "--scope", `["source"]`, "--ssh-public-key", "public")
			}
			if code := app.run(t.Context(), append(args, tc.flags...)); code != 0 {
				t.Fatal("public CSR refused", code, diagnostic.String())
			}
			inputs, _, calls := h.Observed()
			want := apicontract.UplinkAddArgs{Identity: "agent", Scope: []string{"source"}, SshPublicKey: "public", CSR: string(csr)}
			if calls != 1 || !reflect.DeepEqual(inputs[0], want) {
				t.Fatalf("CSR arguments=%+v calls=%d want=%+v", inputs, calls, want)
			}
		})
	}
}

func TestRequiredFlagPreservesFlagLikeValue(t *testing.T) {
	for _, value := range []string{"--help", "-h", "--json", "--detail", "-o", "--url=https://other.invalid", "--token-file=other", "--", "-value"} {
		t.Run(value, func(t *testing.T) {
			b := fake.Bindings()
			h := &fake.Handler[apicontract.UplinkAddArgs, apicontract.Identity]{}
			b.UplinkAdd.Handler = h
			app, _, diagnostic := fixture(t, b)
			args := []string{"uplink", "add", "--identity", "agent", "--scope", `["source"]`, "--reason", value, "--ssh-public-key", "public"}
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal("flag-like value refused", code, diagnostic.String())
			}
			inputs, _, calls := h.Observed()
			if calls != 1 || inputs[0].Reason != value || inputs[0].SshPublicKey != "public" {
				t.Fatalf("flag-like value lost: inputs=%+v calls=%d want=%q", inputs, calls, value)
			}
		})
	}
}

func TestCommonFlagPreservesFlagLikeValue(t *testing.T) {
	for _, flag := range []string{"url", "token-file", "ca-file", "client-cert", "client-key", "bearer-file"} {
		options, rest, problems := parseCommon([]string{"uplink", "add", "--" + flag, "--literal"})
		if len(problems) != 0 || !reflect.DeepEqual(rest, []string{"uplink", "add"}) {
			t.Fatal("common flag lost required value", flag, options, rest, problems)
		}
		found := false
		for _, f := range append(transportFlags(&options), bearerFlags(&options)...) {
			if f.name == flag {
				found = *f.value == "--literal"
			}
		}
		if !found {
			t.Fatal("common flag did not retain literal value", flag)
		}
	}
}

func TestCSRFileRefusesBeforeTransmission(t *testing.T) {
	t.Parallel()
	private, csr := renewalKey(t)
	dir := t.TempDir()
	publicPath, inputPath := filepath.Join(dir, "public.csr"), filepath.Join(dir, "input")
	if err := os.WriteFile(publicPath, csr, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body, problem string
		flags               []string
	}{
		{"private-key", string(private), "one public PEM CSR", []string{"--csr-file", inputPath}},
		{"extra-private-key", string(csr) + string(private), "one public PEM CSR", []string{"--csr-file", inputPath}},
		{"invalid", "invalid-input-marker", "one public PEM CSR", []string{"--csr-file", inputPath}},
		{"empty", "", "one public PEM CSR", []string{"--csr-file", inputPath}},
		{"oversized", string(csr) + strings.Repeat(" ", apicontract.EnrollmentBytes), "one public PEM CSR", []string{"--csr-file", inputPath}},
		{"missing", "", "readable public PEM CSR file", []string{"--csr-file", filepath.Join(dir, "absent")}},
		{"directory", "", "readable public PEM CSR file", []string{"--csr-file", dir}},
		{"device", "", "readable public PEM CSR file", []string{"--csr-file", os.DevNull}},
		{"inline-then-file", "", "duplicate argument csr", []string{"--csr", string(csr), "--csr-file", publicPath}},
		{"file-then-inline", "", "duplicate argument csr", []string{"--csr-file", publicPath, "--csr", string(csr)}},
		{"repeated-file", "", "duplicate argument csr", []string{"--csr-file", publicPath, "--csr-file", publicPath}},
		{"stdin-conflict", "", "duplicate argument csr", []string{"-", "--csr-file", publicPath}},
		{"missing-pem", "", "use --csr=<PEM> or --csr-file", []string{"--csr"}},
		{"missing-path", "", "--csr-file requires a value", []string{"--csr-file"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(inputPath, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			app, out, diagnostic := fixture(t, fake.Bindings())
			requests := 0
			transport := app.config.Transport
			app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				return transport.RoundTrip(r)
			})
			args := []string{"uplink", "add"}
			if tc.flags[0] == "-" {
				app.in = strings.NewReader(`{"identity":"agent","scope":["source"],"csr":"already supplied"}`)
			} else {
				args = append(args, "--identity", "agent", "--scope", `["source"]`)
			}
			code := app.run(t.Context(), append(args, tc.flags...))
			if code != 2 || requests != 0 || out.Len() != 0 || !strings.Contains(diagnostic.String(), tc.problem) {
				t.Fatalf("CSR refusal: code=%d requests=%d output=%q diagnostic=%q", code, requests, out.String(), diagnostic.String())
			}
			for _, secret := range []string{string(private), "invalid-input-marker", inputPath} {
				if strings.Contains(diagnostic.String(), secret) {
					t.Fatal("CSR refusal disclosed input")
				}
			}
		})
	}
}

func TestReviewCSRFileRejectsSkippedPrefix(t *testing.T) {
	private, csr := renewalKey(t)
	cases := map[string]string{
		"malformed-prefix":       "-----BEGIN CERTIFICATE REQUEST-----\nPRIVATE-DATA-MARKER\n" + string(csr),
		"incomplete-private-key": "-----BEGIN CERTIFICATE REQUEST-----\n" + strings.ReplaceAll(string(private), "-----END PRIVATE KEY-----\n", "") + string(csr),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input.csr")
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			b := fake.Bindings()
			h := &fake.Handler[apicontract.UplinkAddArgs, apicontract.Identity]{}
			b.UplinkAdd.Handler = h
			app, out, diagnostic := fixture(t, b)
			requests := 0
			transport := app.config.Transport
			app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				return transport.RoundTrip(r)
			})
			code := app.run(t.Context(), []string{"uplink", "add", "--identity", "agent", "--scope", `["source"]`, "--csr-file", path})
			inputs, _, calls := h.Observed()
			transmittedWholeFile := calls == 1 && inputs[0].CSR == body
			if code != 2 || requests != 0 || calls != 0 || out.Len() != 0 {
				t.Fatalf("non-public prefix accepted: code=%d requests=%d handlerCalls=%d transmittedWholeFile=%v diagnostic=%q", code, requests, calls, transmittedWholeFile, diagnostic.String())
			}
			if !strings.Contains(diagnostic.String(), "one public PEM CSR") || strings.Contains(diagnostic.String(), path) || strings.Contains(diagnostic.String(), "PRIVATE") {
				t.Fatal("CSR refusal disclosed input or omitted remedy", diagnostic.String())
			}
		})
	}
}

func TestReviewCSRFileRejectsFIFO(t *testing.T) {
	t.Parallel()
	if path := os.Getenv("OBERTH_REVIEW_CSR_FIFO"); path != "" {
		if _, err := readCSRFile(path); err == nil {
			t.Fatal("FIFO accepted")
		}
		return
	}
	path := filepath.Join(t.TempDir(), "input.csr")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReviewCSRFileRejectsFIFO$")
	cmd.Env = append(os.Environ(), "OBERTH_REVIEW_CSR_FIFO="+path)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatal("CSR FIFO read did not return; byte limit does not bound blocking open")
	}
	if err != nil {
		t.Fatalf("child failed: %v %s", err, output)
	}
}

func TestCSRFileRefusesBufferedFIFO(t *testing.T) {
	t.Parallel()
	if path := os.Getenv("OBERTH_TEST_CSR_STREAM"); path != "" {
		assertCSRFileSourceRefused(t, path)
		return
	}
	path := filepath.Join(t.TempDir(), "input.csr")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	// Retain the buffered bytes after the writer closes, without a blocking open.
	reader, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	_, csr := renewalKey(t)
	if _, err := writer.Write(csr); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCSRFileRefusesBufferedFIFO$")
	cmd.Env = append(os.Environ(), "OBERTH_TEST_CSR_STREAM="+path)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatal("CSR FIFO read did not return")
	}
	if err != nil {
		t.Fatalf("child failed: %v %s", err, output)
	}
}

func assertCSRFileSourceRefused(t *testing.T, path string) {
	t.Helper()
	app, out, diagnostic := fixture(t, fake.Bindings())
	requests := 0
	transport := app.config.Transport
	app.config.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		return transport.RoundTrip(r)
	})
	code := app.run(t.Context(), []string{"uplink", "add", "--identity", "agent", "--scope", `["source"]`, "--csr-file", path})
	if code != 2 || requests != 0 || out.Len() != 0 || !strings.Contains(diagnostic.String(), "readable public PEM CSR file") || strings.Contains(diagnostic.String(), path) {
		t.Fatalf("stream source not refused before transport: code=%d requests=%d output=%q diagnostic=%q", code, requests, out.String(), diagnostic.String())
	}
}

func TestCSRHelpAndDocumentation(t *testing.T) {
	app, out, diagnostic := fixture(t, fake.Bindings())
	if code := app.run(t.Context(), []string{"uplink", "add", "--help"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"--csr=<PEM>", "--csr-file (path)", "keep its private key local"} {
		if !strings.Contains(text, want) {
			t.Fatal("CSR help omits", want, text)
		}
	}
	if commandCatalogue()["uplink add"].Flags["--csr-file"] != 1 {
		t.Fatal("CSR file flag missing from command catalogue")
	}
	doc, err := os.ReadFile("../../docs/operations.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--csr-file x.csr", `--csr "$(cat x.csr)"`, `--csr="$(cat x.csr)"`} {
		if !strings.Contains(string(doc), want) {
			t.Fatal("CSR guidance omits", want)
		}
	}
}
