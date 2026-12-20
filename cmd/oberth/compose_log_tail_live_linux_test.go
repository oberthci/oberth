//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	typed "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	fakerest "k8s.io/client-go/rest/fake"
)

func TestComposedRunningTailReadsLiveSnapshot(t *testing.T) {
	f := composeFixture(t, composeBinary(t))
	text := &atomic.Pointer[string]{}
	text.Store(new(""))
	var unavailable, eof atomic.Bool
	var delay atomic.Int64
	var opens, closes atomic.Int32
	cluster := liveTailCluster{cursorLogCluster{Interface: f.kube, text: text}, &unavailable, &eof, &delay, &opens, &closes}
	native := f.deps.constructors.NativeNew
	f.deps.constructors.NativeNew = func(ctx context.Context, c *composition) (Part, error) {
		c.owners.cluster.Kube = cluster
		return native(ctx, c)
	}
	f.prepareCommit(t)
	f.prepareAdministrator(t)
	_, done := f.run(t)
	f.checkStarting(t, done)
	f.waitStarted(t, done)
	f.bindClient(t)
	if output, err := f.pushResult(t, "refs/heads/live-tail", "-o", "oberth.run=1"); err != nil {
		t.Fatal(output, err)
	}
	run := f.waitRun(t, func(r stateport.Run) bool { return r.Origin.WorkflowUID != "" })
	f.deliverSource(t, run)
	f.waitRun(t, func(r stateport.Run) bool { return r.Status == stepmodel.RunRunning })
	for _, tc := range []liveTailCase{
		{name: "named", text: "old\nlast one\nlast two\n", want: "last one\nlast two\n", args: []string{"build", "--limit", "2"}},
		{name: "whole", text: "old\nlast one\nlast two\n", want: "last one\nlast two\n", args: []string{"--limit", "2"}},
		{name: "delayed first bytes", text: "old\nlast one\nlast two\n", want: "last one\nlast two\n", args: []string{"build", "--limit", "2"}, delay: 300 * time.Millisecond},
		{name: "pages", text: "old\n" + strings.Repeat("middle\n", 7) + "last one\nlast two\n", want: "last one\nlast two\n", omit: "middle", args: []string{"build", "--limit", "2"}},
		{name: "large source small tail", text: strings.Repeat(strings.Repeat("x", 79)+"\n", 6554) + strings.Repeat("last\n", 10), want: strings.Repeat("last\n", 10), omit: "xxxx", args: []string{"build", "--limit", "10"}, maxReads: 4},
		{name: "default limit", text: strings.Repeat("discard\n", 250) + strings.Repeat("keep\n", 200), want: strings.Repeat("keep\n", 120), omit: "discard"},
		{name: "pattern", text: "match old\nnoise\nmatch last\n", want: "match last\n", omit: "match old", args: []string{"build", "--limit", "1", "--pattern", "match"}},
		{name: "empty", want: "Step is running; no output yet."},
		{name: "fragment", text: "complete\nunfinished", want: "complete\nunfinished\n"},
		{name: "kubelet EOF fragment", text: "complete\nunfinished", want: "complete\nunfinished\n", eof: true},
		{name: "unavailable", unavailable: true, want: "Live log is unavailable.", code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster.checkSnapshot(t, f, run, tc)
		})
	}
	t.Run("json unchanged", func(t *testing.T) {
		unavailable.Store(false)
		checkComposedTailJSON(t, f, run, &opens)
	})
}

type liveTailCase struct {
	name, text, want, omit string
	args                   []string
	unavailable            bool
	eof                    bool
	code                   int
	delay                  time.Duration
	maxReads               int32
}

func (cluster liveTailCluster) checkSnapshot(t *testing.T, f *composedFixture, run stateport.Run, tc liveTailCase) {
	t.Helper()
	cluster.text.Store(new(tc.text))
	cluster.unavailable.Store(tc.unavailable)
	cluster.eof.Store(tc.eof)
	cluster.delay.Store(int64(tc.delay))
	app, out, diagnostic := f.revokeApplication(t)
	reads := countTailRequests(&app, tc.maxReads)
	app.config.Wait = func(context.Context, time.Duration) error {
		t.Error("snapshot waited for future output")
		return context.Canceled
	}
	args := append([]string{"log", run.ID, "--tail"}, tc.args...)
	code := app.run(t.Context(), args)
	output := out.String() + diagnostic.String()
	checkLiveTailOutput(t, tc, code, output)
	if tc.maxReads > 0 && reads.Load() > tc.maxReads {
		t.Fatal("tail used its display limit as page size", reads.Load())
	}
	f.owners.sources.mu.Lock()
	sessions := len(f.owners.sources.entries)
	f.owners.sources.mu.Unlock()
	if sessions != 0 || cluster.opens.Load() != cluster.closes.Load() {
		t.Fatal("snapshot left a live source", sessions, cluster.opens.Load(), cluster.closes.Load())
	}
	entries, err := f.owners.c.logs.Containers(t.Context(), run.ID)
	if err != nil || len(entries) != 1 || entries[0].State != runlog.Following || entries[0].SourceBytes != 0 {
		t.Fatal("fixture stored capture", entries, err)
	}
}

func countTailRequests(app *application, limit int32) *atomic.Int32 {
	reads := &atomic.Int32{}
	transport := app.config.Transport
	app.config.Transport = testTransport(func(q *http.Request) (*http.Response, error) {
		call, err := readEarlyLogCall(q)
		if err != nil {
			return nil, err
		}
		if call.Params.Name == "run_logs" && !call.Params.Arguments.SourceClose {
			if count := reads.Add(1); limit > 0 && count > limit {
				return nil, context.Canceled
			}
		}
		return transport.RoundTrip(q)
	})
	return reads
}

func checkLiveTailOutput(t *testing.T, tc liveTailCase, code int, output string) {
	t.Helper()
	if code != tc.code || !strings.Contains(output, tc.want) || strings.Contains(output, "old\n") || strings.Contains(output, "capture incomplete") || tc.omit != "" && strings.Contains(output, tc.omit) {
		t.Fatal(code, output)
	}
	if tc.name == "default limit" && strings.Count(output, "keep\n") != 120 {
		t.Fatal("tail changed the default line limit", output)
	}
}

func checkComposedTailJSON(t *testing.T, f *composedFixture, run stateport.Run, opens *atomic.Int32) {
	t.Helper()
	app, out, diagnostic := f.revokeApplication(t)
	if code := app.run(t.Context(), []string{"run", "get", run.ID, "--view", "full", "--json"}); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	var want, got apicontract.RunRecord
	if err := json.Unmarshal(out.Bytes(), &want); err != nil {
		t.Fatal(err)
	}
	before := opens.Load()
	out.Reset()
	if code := app.run(t.Context(), []string{"log", run.ID, "build", "--tail", "--json"}); code != 0 || diagnostic.Len() != 0 || opens.Load() != before {
		t.Fatal("JSON tail changed", code, out.String(), diagnostic.String())
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	got.LogUsage.SampledAt = want.LogUsage.SampledAt
	if !reflect.DeepEqual(got, want) {
		t.Fatal("JSON tail changed the run record", got, want)
	}
}

type liveTailCluster struct {
	cursorLogCluster
	unavailable   *atomic.Bool
	eof           *atomic.Bool
	delay         *atomic.Int64
	opens, closes *atomic.Int32
}

func (c liveTailCluster) CoreV1() typed.CoreV1Interface {
	return liveTailCore{c.cursorLogCluster.CoreV1(), c}
}

type liveTailCore struct {
	typed.CoreV1Interface
	cluster liveTailCluster
}

func (c liveTailCore) Pods(namespace string) typed.PodInterface {
	return liveTailPods{c.CoreV1Interface.Pods(namespace), c.cluster}
}

type liveTailPods struct {
	typed.PodInterface
	cluster liveTailCluster
}

func (p liveTailPods) GetLogs(_ string, opts *core.PodLogOptions) *rest.Request {
	client := &fakerest.RESTClient{NegotiatedSerializer: scheme.Codecs.WithoutConversion(), GroupVersion: core.SchemeGroupVersion,
		Client: fakerest.CreateHTTPClient(func(*http.Request) (*http.Response, error) {
			if p.cluster.unavailable.Load() {
				return nil, fmt.Errorf("fixture log access failed")
			}
			if opts.Follow {
				return nil, fmt.Errorf("snapshot must use a finite cursor")
			}
			p.cluster.opens.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Body: &liveTailStream{reader: strings.NewReader(*p.cluster.text.Load()), closed: make(chan struct{}), closes: p.cluster.closes, eof: !opts.Follow || p.cluster.eof.Load(), delay: time.Duration(p.cluster.delay.Load())}}, nil
		}),
	}
	return client.Request()
}

type liveTailStream struct {
	reader *strings.Reader
	closed chan struct{}
	closes *atomic.Int32
	eof    bool
	delay  time.Duration
}

func (s *liveTailStream) Read(p []byte) (int, error) {
	if s.delay > 0 {
		timer := time.NewTimer(s.delay)
		defer timer.Stop()
		s.delay = 0
		select {
		case <-timer.C:
		case <-s.closed:
			return 0, io.EOF
		}
	}
	n, err := s.reader.Read(p)
	if err == io.EOF && !s.eof {
		<-s.closed
	}
	return n, err
}

func (s *liveTailStream) Close() error {
	close(s.closed)
	s.closes.Add(1)
	return nil
}
