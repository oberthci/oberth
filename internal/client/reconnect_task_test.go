package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func lostTaskClient(t *testing.T, cause error, handler http.HandlerFunc, away func(time.Duration) bool) (*Client, *atomic.Int32) {
	t.Helper()
	cert, key := certificate(t, 1, "listener.test")
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	listener := &tlsMemoryListener{incoming: make(chan net.Conn), closed: make(chan struct{})}
	server := &http.Server{Handler: handler, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	t.Cleanup(func() { _ = server.Close(); _ = listener.Close(); <-done })
	start := (Config{}).Time()
	attempts := &atomic.Int32{}
	var peersMu sync.Mutex
	var peers []net.Conn
	rt := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: "listener.test", Time: fake.NewClock().Now}, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		attempts.Add(1)
		if away != nil && away((Config{}).Time().Sub(start)) {
			return nil, refusedConnection()
		}
		conn, err := listener.dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		peersMu.Lock()
		peers = append(peers, conn)
		peersMu.Unlock()
		return &forwardEndConn{Conn: conn, cause: cause}, nil
	}}
	c, err := New(Config{Options: Options{URL: "https://listener.test"}, Transport: rt, Now: (Config{}).Time, Wait: (Config{}).WaitFor})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	// Close raw pipes before simultaneous TLS close-notify writes can block teardown.
	t.Cleanup(func() {
		peersMu.Lock()
		defer peersMu.Unlock()
		for _, peer := range peers {
			_ = peer.Close()
		}
	})
	return c, attempts
}

func taskReply(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"taskId":"observer","status":"working"}}`)
}

func TestLostTaskReplyOutage(t *testing.T) {
	for _, cause := range []error{io.EOF, &net.OpError{Op: "read", Err: syscall.ECONNRESET}} {
		for _, mode := range []string{"gap15", "forever", "always-lost", "twice", "late-loss"} {
			t.Run(mode+"/"+cause.Error(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					checkLostTaskOutage(t, cause, mode)
				})
			})
		}
	}
}

func checkLostTaskOutage(t *testing.T, cause error, mode string) {
	var calls atomic.Int32
	start := (Config{}).Time()
	c, _ := lostTaskClient(t, cause, func(w http.ResponseWriter, _ *http.Request) {
		n := calls.Add(1)
		if n == 1 || mode == "always-lost" || mode == "twice" && n == 2 {
			if mode == "late-loss" {
				timer := time.NewTimer(60 * time.Second)
				defer timer.Stop()
				<-timer.C
			}
			panic(http.ErrAbortHandler)
		}
		taskReply(w)
	}, func(d time.Duration) bool { return lostTaskAway(mode, calls.Load(), d) })
	var notice bytes.Buffer
	c.diagnostic = &notice
	b := bridge{client: c}
	data, err := b.direct(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tasks/get", Params: json.RawMessage(`{"taskId":"observer"}`)})
	elapsed := c.now().Sub(start)
	checkLostTaskOutcome(t, mode, taskOutcome{elapsed, data, err})
	if notice.String() != reconnectNotice+"\n" {
		t.Fatalf("notice=%q", notice.String())
	}
	if mode == "always-lost" && (calls.Load() < 30 || calls.Load() > 45) {
		t.Fatalf("hot loop or changed backoff: calls=%d", calls.Load())
	}

}

func TestLostTaskReplyOtherMethodsAndPartialAnswer(t *testing.T) {
	for _, method := range []string{"tasks/get", "tasks/cancel", "tasks/update", "tools/call", "initialize", "ping"} {
		for _, prefix := range []string{"", "H", "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 1024\r\n\r\n{"} {
			if method == "tasks/get" && prefix == "" {
				continue
			}
			t.Run(method+"/"+prefix, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var calls atomic.Int32
					c, _ := lostTaskClient(t, io.EOF, func(w http.ResponseWriter, _ *http.Request) {
						calls.Add(1)
						conn, buf, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						_, _ = buf.WriteString(prefix)
						_ = buf.Flush()
						_ = conn.Close()
					}, nil)
					start := c.now()
					b := bridge{client: c}
					data, err := b.direct(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: method, Params: json.RawMessage(`{"name":"run_cancel","taskId":"observer"}`)})
					if err == nil || len(data) != 0 || calls.Load() != 1 || c.now() != start {
						t.Fatalf("replayed or accepted partial: calls=%d data=%s err=%v", calls.Load(), data, err)
					}
				})
			})
		}
	}
}

func TestLostTaskReplyBridgeRoutes(t *testing.T) {
	for _, plain := range []bool{false, true} {
		t.Run(map[bool]string{false: "poll", true: "relay"}[plain], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				c, _ := lostTaskClient(t, io.EOF, func(w http.ResponseWriter, _ *http.Request) {
					if calls.Add(1) == 1 {
						panic(http.ErrAbortHandler)
					}
					taskReply(w)
				}, nil)
				cfg := bridgeProfile(t, c.http.Transport)
				cfg.Config.Now, cfg.Config.Wait = (Config{}).Time, (Config{}).WaitFor
				p := newBridgePeer(t, cfg)
				params := map[string]any{"taskId": "observer"}
				if plain {
					params["_meta"] = map[string]any{apicontract.ClientCapabilitiesMeta: map[string]any{}}
				}
				p.send(1, "tasks/get", params)
				if data := p.frame(); bytesContainRPCError(data) || !bytes.Contains(data, []byte(`"id":1`)) || calls.Load() != 2 {
					t.Fatalf("lost task: calls=%d reply=%s", calls.Load(), data)
				}
				p.send("fence", "ping", nil)
				p.frame()
				select {
				case extra := <-p.frames:
					t.Fatalf("extra answer: %s", extra)
				default:
				}
			})
		})
	}
}

func TestLostTaskReplyCancellation(t *testing.T) {
	for _, mode := range []string{"request", "parent-deadline"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkLostTaskCancellation(t, mode)
			})
		})
	}
}

func checkLostTaskCancellation(t *testing.T, mode string) {
	var calls atomic.Int32
	c, _ := lostTaskClient(t, io.EOF, func(w http.ResponseWriter, r *http.Request) {
		req := readBridgeRequest(r)
		if req.Method == "tasks/get" {
			calls.Add(1)
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
	}, nil)
	if mode == "parent-deadline" {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		start := c.now()
		_, err := (&bridge{client: c}).direct(ctx, rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tasks/get"})
		if err == nil || c.now().Sub(start) != 1500*time.Millisecond {
			t.Fatal("renewed parent deadline", c.now().Sub(start), err)
		}
		return
	}
	waiting, stopped := make(chan struct{}), make(chan struct{})
	cfg := bridgeProfile(t, c.http.Transport)
	cfg.Config.Now = (Config{}).Time
	cfg.Config.Wait = func(ctx context.Context, _ time.Duration) error {
		close(waiting)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	p := newBridgePeer(t, cfg)
	p.send(1, "tasks/get", map[string]any{"taskId": "observer"})
	<-waiting
	start := c.now()
	p.send(nil, "notifications/cancelled", map[string]any{"requestId": 1})
	p.send("fence", "ping", nil)
	if frame := p.frame(); !bytes.Contains(frame, []byte(`"id":"fence"`)) {
		t.Fatalf("cancelled request answered: %s", frame)
	}

	<-stopped
	synctest.Wait()
	if calls.Load() != 1 || c.now() != start {
		t.Fatal("cancel waited or resent", calls.Load(), c.now().Sub(start))
	}
	select {
	case frame := <-p.frames:
		t.Fatalf("cancelled reply: %s", frame)
	default:
	}
}

func TestLostTaskReplyCredentialChange(t *testing.T) {
	for _, credential := range []string{"token", "certificate", "key"} {
		t.Run(credential, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls atomic.Int32
				c, _ := lostTaskClient(t, io.EOF, func(http.ResponseWriter, *http.Request) { calls.Add(1); panic(http.ErrAbortHandler) }, nil)
				initial := []byte("first")
				if credential == "certificate" {
					initial, _ = certificate(t, 7)
					c.now = fake.NewClock().Now
				}
				path := privateFile(t, "identity", initial)
				switch credential {
				case "token":
					c.tokenFile = path
				case "certificate":
					c.certificate = path
				case "key":
					c.keyFile = path
				}
				c.wait = func(ctx context.Context, _ time.Duration) error { return WritePrivate(path, []byte("changed")) }
				_, err := (&bridge{client: c}).direct(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tasks/get"})
				if err == nil || calls.Load() != 1 {
					t.Fatal("credential change replayed", calls.Load(), err)
				}
			})
		})
	}
}

func TestLostTaskReplyPermanentAnswers(t *testing.T) {
	for _, mode := range []string{"http", "protocol", "server-error", "bad-json", "trust"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkLostTaskPermanentAnswer(t, mode)
			})
		})
	}
}

func checkLostTaskPermanentAnswer(t *testing.T, mode string) {
	var calls atomic.Int32
	c, _ := lostTaskClient(t, io.EOF, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		writeTaskFailure(w, mode)
	}, nil)
	if mode == "trust" {
		c.wait = func(context.Context, time.Duration) error {
			c.http.Transport.(*http.Transport).TLSClientConfig.RootCAs = x509.NewCertPool()
			return nil
		}
	}
	data, err := (&bridge{client: c}).direct(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "tasks/get"})
	if mode == "server-error" {
		if err != nil || !bytes.Contains(data, []byte(`"error"`)) {
			t.Fatal(string(data), err)
		}
	} else if err == nil {
		t.Fatal("accepted permanent failure", string(data))
	}
	want := int32(2)
	if mode == "trust" {
		want = 1
	}
	if calls.Load() != want {
		t.Fatal("repeated permanent answer", calls.Load(), err)
	}
}

func lostTaskAway(mode string, calls int32, elapsed time.Duration) bool {
	switch mode {
	case "gap15":
		return calls > 0 && elapsed < 15*time.Second
	case "forever":
		return calls > 0
	case "late-loss":
		return elapsed >= 60*time.Second
	case "twice":
		return calls > 0 && elapsed < 10*time.Second || calls > 1 && elapsed < 25*time.Second
	}
	return false
}

type taskOutcome struct {
	elapsed time.Duration
	data    []byte
	err     error
}

func checkLostTaskOutcome(t *testing.T, mode string, result taskOutcome) {
	elapsed, data, err := result.elapsed, result.data, result.err
	exhausted := mode == "forever" || mode == "always-lost" || mode == "late-loss"
	if exhausted {
		want := 75 * time.Second
		if mode == "late-loss" {
			want += 60 * time.Second
		}
		if err == nil || elapsed != want || len(data) != 0 {
			t.Fatalf("outage: elapsed=%s data=%s err=%v", elapsed, data, err)
		}
	} else if err != nil || !bytes.Contains(data, []byte(`"taskId":"observer"`)) || elapsed < 15*time.Second || elapsed > 27*time.Second {
		t.Fatalf("recovery: elapsed=%s data=%s err=%v", elapsed, data, err)
	}

}

func writeTaskFailure(w http.ResponseWriter, mode string) {
	w.Header().Set("Content-Type", "application/json")
	switch mode {
	case "http":
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"reason":"Unavailable."}`)
	case "protocol":
		_, _ = io.WriteString(w, `{"jsonrpc":"wrong","id":1,"result":{}}`)
	case "server-error":
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"Refused."}}`)
	default:
		_, _ = io.WriteString(w, `{`)
	}

}

func TestLostTaskReplyEOFDrainsAcceptedQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls, ends atomic.Int32
		c, _ := lostTaskClient(t, io.EOF, acceptedQuestionHandler(t, &calls, &ends), nil)
		waiting, release := make(chan struct{}), make(chan struct{})
		cfg := bridgeProfile(t, c.http.Transport)
		cfg.Config.Now = (Config{}).Time
		cfg.Config.Wait = func(ctx context.Context, _ time.Duration) error {
			close(waiting)
			select {
			case <-release:
				return ctx.Err()
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		p := newBridgePeer(t, cfg)
		p.send(1, "tasks/get", map[string]any{"taskId": "observer"})
		<-waiting
		_ = p.input.Close()
		synctest.Wait()
		select {
		case err := <-p.done:
			t.Fatalf("EOF ended accepted question: %v", err)
		default:
		}
		close(release)
		reply := <-p.frames
		if err := <-p.done; err != nil {
			t.Fatal(err)
		}
		if bytesContainRPCError(reply) || !bytes.Contains(reply, []byte(`"id":1`)) || calls.Load() != 2 || ends.Load() != 1 {
			t.Fatalf("accepted question lost: reads=%d ends=%d reply=%s", calls.Load(), ends.Load(), reply)
		}
		synctest.Wait()
		select {
		case extra := <-p.frames:
			t.Fatalf("extra answer: %s", extra)
		default:
		}
	})
}

func acceptedQuestionHandler(t *testing.T, reads, ends *atomic.Int32) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method == apicontract.SessionEndMethod {
			ends.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if req.Method != "tasks/get" {
			t.Errorf("unexpected method %s", req.Method)
			return
		}
		if reads.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		taskReply(w)
	}
}
