package main

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/argojob"
	argofake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestArmedLogStreamSuccessPreservesSource(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "held", true: "unknown"}[unknown], func(t *testing.T) {
			f, pods, caller := heldLogReader(t)
			if unknown {
				pods.ExecFunc = func(_ context.Context, _ argojob.ExecRequest) error { return io.ErrUnexpectedEOF }
				f.observe(t)
			}
			f.owner.service = f.svc
			source, err := (serverStreams{f.owner}).OpenLog(liveLogContext(t), caller, apicontract.ContainerArgs{ID: f.run.ID, NodeID: "node", Container: "main", Follow: true})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = source.Close() }()
			body := make([]byte, len(pods.text))
			if _, err := io.ReadFull(source, body); err != nil || string(body) != pods.text || !pods.options.Follow || pods.options.TailLines != nil || pods.options.LimitBytes != nil || pods.Opens != 1 {
				t.Fatal("native stream changed bytes or read options", string(body), pods.options, pods.Opens, err)
			}
		})
	}
}

func TestUnarmedLogStreamFailureUnchanged(t *testing.T) {
	reader, run, entry, svc := unassistedLogFixture(t)
	reader.owner.service = svc
	fault := errors.New("private workflow lookup failure")
	reader.owner.native = argojob.New(argojob.Config{Runs: reader.owner.c.store, Workflows: &argofake.Workflows{GetError: fault}})
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", AuthMethod: "cert", Admin: true}}
	_, _, want := reader.owner.native.Find(t.Context(), run)
	source, got := serverStreams(reader).OpenLog(t.Context(), caller, apicontract.ContainerArgs{ID: run.ID, NodeID: entry.NodeID, Container: entry.Container, Follow: true})
	if source != nil || !errors.Is(got, fault) || publicerr.Classify(got).Reason() != publicerr.Classify(want).Reason() {
		t.Fatal("unarmed stream failure changed", source, got, want)
	}
}

type storedTailWebReceipt struct {
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func TestUnknownHoldStoredTailWeb(t *testing.T) {
	for _, stored := range []bool{false, true} {
		for _, failure := range []string{"transport", "lookup", "public cause"} {
			t.Run(map[bool]string{false: "empty", true: "stored"}[stored]+"/"+failure, func(t *testing.T) {
				checkUnknownHoldWeb(t, stored, failure)
			})
		}
	}
}

func checkUnknownHoldWeb(t *testing.T, stored bool, failure string) {
	t.Helper()
	f, pods, caller := unknownHoldLogReader(t, stored)
	if failure == "lookup" {
		failUnknownHoldLookup(t, f, caller)
	}
	if failure == "public cause" {
		pods.fault = publicerr.New(publicerr.Unavailable, "private transport unavailable", "Inspect the private cluster address.", nil)
	}
	server := storedTailWebServer(t, f, caller)
	receipts := map[string]storedTailWebReceipt{}
	for _, native := range []bool{false, true} {
		suffix := "/logs?step=build&tail=true&limit=500&raw=true"
		if native {
			if !stored {
				continue
			}
			suffix = "/containerlog?node_id=node&container=main&tail=true&limit=500&raw=true"
		}
		receipts[map[bool]string{false: "step", true: "container"}[native]] = storedTailWebSnapshot(t, server, "/api/runs/"+f.run.ID+suffix, stored)
	}
	receipts["stream"] = storedTailWebRead(t, server, "/api/runs/"+f.run.ID+"/containerlog/stream?node_id=node&container=main")
	storedTailWebRender(t, receipts)
	var diagnostic struct{ Reason, Remedy string }
	stream := receipts["stream"]
	if stream.Status != http.StatusServiceUnavailable || json.Unmarshal(stream.Body, &diagnostic) != nil || diagnostic.Reason != "Live log is unavailable." || diagnostic.Remedy != liveLogFailure(nil).Remedy() {
		t.Fatalf("stream lost the shared safe explanation: %d %s", stream.Status, stream.Body)
	}
}

func storedTailWebSnapshot(t *testing.T, server *api.Server, path string, stored bool) storedTailWebReceipt {
	t.Helper()
	receipt := storedTailWebRead(t, server, path)
	var result apicontract.LogResult
	if receipt.Status != http.StatusOK || json.Unmarshal(receipt.Body, &result) != nil || !result.Meta.Follow {
		t.Fatalf("raw browser checkpoint changed: %s %d %s", path, receipt.Status, receipt.Body)
	}
	want := ""
	if stored {
		want = unknownStoredOutput + unknownStoredBanner
	}
	if result.Content != want || stored && result.Meta.FollowSkipBytes != int64(len(unknownStoredOutput)) {
		t.Fatal("raw browser checkpoint lost retained bytes or offsets", result)
	}
	return receipt
}

func storedTailWebServer(t *testing.T, f *heldStatusFixture, caller apicontract.Caller) *api.Server {
	t.Helper()
	f.owner.service = f.svc
	bindings := f.svc.Bindings()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	clock := apifake.NewClock()
	server, err := api.New(api.Config{Registry: registry, Views: f.svc.Views(), Auth: apifake.NewAuth(caller), Runtime: clock.Runtime(), Classify: publicerr.Classify, Diagnostics: &apifake.Diagnostics{}, FailureLog: slog.New(slog.NewTextHandler(io.Discard, nil)), Streams: serverStreams{f.owner}, Enroll: &apifake.Handler[model.InviteRedemption, model.InviteCertificate]{}, Observations: apifake.NewObservations(bindings, clock.Now, clock.Nonce)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.BeginDrain)
	return server
}

func storedTailWebRead(t *testing.T, server *api.Server, path string) storedTailWebReceipt {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer valid")
	reply := httptest.NewRecorder()
	server.Handler().ServeHTTP(reply, request)
	if strings.Contains(reply.Body.String(), "private") {
		t.Fatal("private diagnostic escaped", reply.Body.String())
	}
	return storedTailWebReceipt{Status: reply.Code, Body: json.RawMessage(reply.Body.Bytes())}
}

// Render the real HTTP receipts with production request and DOM helpers. Only
// external I/O and the next retry wait are replaced; Chromium uses virtual time.
func storedTailWebRender(t *testing.T, receipts map[string]storedTailWebReceipt) {
	t.Helper()
	chromium, err := exec.LookPath("chromium")
	if err != nil {
		t.Log("Chromium unavailable; HTTP assertions still run")
		return
	}
	app, err := os.ReadFile("../../internal/api/ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	logs, err := os.ReadFile("../../internal/api/ui/log.js")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(receipts)
	if err != nil {
		t.Fatal(err)
	}
	page := `<!doctype html><meta name="oberth-ui" content="test"><header></header><main id="main"></main><div id="notice"></div><div id="signin"></div><pre id="receipt">pending</pre>`
	for _, source := range []string{"const receipts = " + string(data) + ";", strings.Split(string(app), `signin.querySelector("form")`)[0], string(logs), storedTailWebScript()} {
		page += "<script>" + strings.ReplaceAll(source, "</script", `<\/script`) + "</script>"
	}
	directory := t.TempDir()
	path := filepath.Join(directory, "test.html")
	if err := os.WriteFile(path, []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	location := (&url.URL{Scheme: "file", Path: path}).String()
	command := exec.CommandContext(t.Context(), chromium, "--headless", "--no-sandbox", "--disable-dev-shm-usage", "--disable-gpu", "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--disable-component-update", "--disable-sync", "--user-data-dir="+filepath.Join(directory, "profile"), "--virtual-time-budget=3000", "--dump-dom", location)
	output, err := command.Output()
	if err != nil {
		t.Fatal("browser failed", err)
	}
	_, result, found := strings.Cut(string(output), `<pre id="receipt">`)
	result, _, _ = strings.Cut(result, "</pre>")
	result = html.UnescapeString(result)
	if !found || result != "PASS" {
		t.Fatal("browser lost retained bytes or live failure explanation", result)
	}
}

func storedTailWebScript() string {
	return `
function upstreamURL(path) { return path; }
function reached() {}
function params(values) { return new URLSearchParams(Object.entries(values).filter(([,v]) => v !== undefined && v !== null && v !== "")).toString(); }
let testView;
async function waitRetry() { testView.logs.abort(); }
(async () => {
 const results = [];
 for (const native of [false, true].filter(native => !native || receipts.container)) {
  const reads = [], receipt = receipts[native ? 'container' : 'step'];
  window.fetch = async path => {
   reads.push(path);
   const reply = path.includes('/stream?') ? receipts.stream : receipt;
   return new Response(JSON.stringify(reply.body), {status:reply.status, headers:{'Content-Type':'application/json'}});
  };
  testView = {logs:new AbortController(), runStatus:'running', logStep:{status:'unknown',display_reason:'hold state unknown'}};
  const regions = {output:h('pre'), status:h('div'), controls:h('div')};
  main.append(regions.status, regions.output, regions.controls);
  await loadLog(testView, '/api/runs/abcdef1234567890abcdef1234567890', native ? {node_id:'node',container:'main'} : {step:'build'}, regions, false);
  const result = {reads, output:regions.output.textContent, status:regions.status.textContent};
  result.pass = reads.length === 2 && reads[0].includes('raw=true') && reads[1].includes('/containerlog/stream?') && result.output === receipt.body.content && result.status.includes('Live log is unavailable.') && result.status.includes('Read the run status and retry the log;') && !result.status.includes('private');
  results.push(result);
 }
 document.querySelector('#receipt').textContent = results.every(result => result.pass) ? 'PASS' : JSON.stringify(results);
})().catch(error => {document.querySelector('#receipt').textContent=error.stack;});`
}
