package sshserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/sshserver/sshtest"
	"golang.org/x/crypto/ssh"
)

func refusalFixture(t *testing.T, now func() time.Time) (*Server, *bytes.Buffer, *ssh.ServerConfig) {
	t.Helper()
	var logs bytes.Buffer
	server, err := New(Config{Signer: signer(t), Now: now, Logger: slog.New(slog.NewJSONHandler(&logs, nil)),
		Lookup: func(context.Context, ssh.PublicKey) (Identity, error) { return Identity{}, &UnregisteredError{} },
		Run:    func(context.Context, Session) error { t.Error("refused key reached Git"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	left, right := sshtest.Pipe()
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	return server, &logs, server.handshakeConfig(t.Context(), right, &peer{})
}

func refusalLines(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(logs.String()))
	var lines []map[string]any
	for {
		var line map[string]any
		if err := decoder.Decode(&line); err == io.EOF {
			return lines
		} else if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
}

func TestUnregisteredKeyLogsOnlyFingerprint(t *testing.T) {
	_, logs, config := refusalFixture(t, func() time.Time { return time.Unix(100, 0) })
	key := signer(t).PublicKey()
	if _, err := config.PublicKeyCallback(nil, key); err == nil {
		t.Fatal("unregistered key accepted")
	}
	lines := refusalLines(t, logs)
	if len(lines) != 1 {
		t.Fatalf("got %d refusal lines, want 1", len(lines))
	}
	want := map[string]any{"reason": "unregistered", "fingerprint": ssh.FingerprintSHA256(key),
		"key_type": key.Type(), "remote": "127.0.0.1:2222", "msg": "SSH public key refused", "level": "WARN"}
	line := lines[0]
	if _, ok := line["time"].(string); !ok {
		t.Fatal("missing log timestamp")
	}
	delete(line, "time")
	if len(line) != len(want) {
		t.Fatalf("unexpected fields: %v", line)
	}
	for field, value := range want {
		if line[field] != value {
			t.Errorf("%s = %v, want %v", field, line[field], value)
		}
	}
	for _, material := range []string{string(key.Marshal()), base64.StdEncoding.EncodeToString(key.Marshal()), string(ssh.MarshalAuthorizedKey(key))} {
		if strings.Contains(logs.String(), material) {
			t.Fatal("log contains public key material")
		}
	}
}

func TestRefusalLogRateLimit(t *testing.T) {
	now := time.Unix(100, 0)
	_, logs, config := refusalFixture(t, func() time.Time { return now })
	key := signer(t).PublicKey()
	for range 3 {
		_, _ = config.PublicKeyCallback(nil, key)
	}
	now = now.Add(time.Minute - time.Nanosecond)
	_, _ = config.VerifiedPublicKeyCallback(nil, key, nil, "")
	if got := len(refusalLines(t, logs)); got != 1 {
		t.Fatalf("within one minute got %d refusal lines, want 1", got)
	}
	now = now.Add(time.Nanosecond)
	_, _ = config.PublicKeyCallback(nil, key)
	if got := len(refusalLines(t, logs)); got != 2 {
		t.Fatalf("at expiry got %d refusal lines, want 2", got)
	}
}

func TestRefusalLogTableBoundAndLazyExpiry(t *testing.T) {
	now := time.Unix(100, 0)
	server, logs, config := refusalFixture(t, func() time.Time { return now })
	first := signer(t).PublicKey()
	_, _ = config.PublicKeyCallback(nil, first)
	for i := 0; i < refusalLogLimit+10; i++ {
		_, _ = config.PublicKeyCallback(nil, refusalKey(t, i))
		if len(server.refusals) > refusalLogLimit {
			t.Fatalf("table grew to %d", len(server.refusals))
		}
	}
	_, _ = config.PublicKeyCallback(nil, first)
	if len(server.refusals) != refusalLogLimit || len(refusalLines(t, logs)) != refusalLogLimit+1 {
		t.Fatal("full table evicted live entries or logged untracked keys")
	}
	now = now.Add(time.Minute)
	_, _ = config.PublicKeyCallback(nil, first)
	if len(server.refusals) != 1 || len(refusalLines(t, logs)) != refusalLogLimit+2 {
		t.Fatal("expired entries were not reclaimed on the next refusal")
	}
}

func refusalKey(t *testing.T, index int) ssh.PublicKey {
	t.Helper()
	data := make(ed25519.PublicKey, ed25519.PublicKeySize)
	data[0], data[1] = byte(index), byte(index>>8)
	key, err := ssh.NewPublicKey(data)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestRefusalLogRegisteredKeysSurviveSaturation(t *testing.T) {
	server, logs, config := refusalFixture(t, func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) })
	for i := range refusalLogLimit {
		_, _ = config.PublicKeyCallback(nil, refusalKey(t, i))
	}
	logs.Reset()
	server.config.Lookup = func(context.Context, ssh.PublicKey) (Identity, error) {
		return Identity{}, &UnregisteredError{Revoked: true}
	}
	revoked := signer(t).PublicKey()
	for range 2 {
		_, _ = config.PublicKeyCallback(nil, revoked)
	}
	server.config.Lookup = func(context.Context, ssh.PublicKey) (Identity, error) {
		return Identity{Actor: "actor", CanAccess: func(string) bool { return false }}, nil
	}
	scoped := signer(t)
	scopeRefusalAttempts(t, server, scoped)
	lines := refusalLines(t, logs)
	if len(lines) != 2 || lines[0]["reason"] != "revoked" || lines[0]["fingerprint"] != ssh.FingerprintSHA256(revoked) ||
		lines[1]["reason"] != "out of scope" || lines[1]["fingerprint"] != ssh.FingerprintSHA256(scoped.PublicKey()) {
		t.Fatalf("registered refusal logs at saturation: %v", lines)
	}
	if len(server.refusals) != refusalLogLimit+2 {
		t.Fatalf("registered keys were not tracked: %d entries", len(server.refusals))
	}
}

func TestRefusalLogSuppressionSummary(t *testing.T) {
	now := time.Unix(100, 0)
	_, logs, config := refusalFixture(t, func() time.Time { return now })
	fill := func() {
		for i := range refusalLogLimit {
			_, _ = config.PublicKeyCallback(nil, refusalKey(t, i))
		}
	}
	fill()
	logs.Reset()
	unknown := refusalKey(t, refusalLogLimit)
	_, _ = config.PublicKeyCallback(nil, unknown) // First summary includes this attempt.
	for range 3 {
		_, _ = config.PublicKeyCallback(nil, unknown)
	}
	now = now.Add(time.Minute - time.Nanosecond)
	_, _ = config.PublicKeyCallback(nil, unknown)
	checkRefusalSummary(t, logs, 1)
	now = now.Add(time.Nanosecond)
	fill() // Expire and refill the table before the next suppressed attempt.
	logs.Reset()
	_, _ = config.PublicKeyCallback(nil, unknown)
	for range 2 {
		_, _ = config.PublicKeyCallback(nil, unknown)
	}
	checkRefusalSummary(t, logs, 5)
	now = now.Add(time.Minute)
	fill()
	logs.Reset()
	_, _ = config.PublicKeyCallback(nil, unknown)
	checkRefusalSummary(t, logs, 3)
}

func checkRefusalSummary(t *testing.T, logs *bytes.Buffer, count float64) {
	t.Helper()
	lines := refusalLines(t, logs)
	if len(lines) != 1 {
		t.Fatalf("got %d summary lines, want 1", len(lines))
	}
	want := map[string]any{"reason": "unregistered table full", "count": count,
		"msg": "SSH refusal logs suppressed", "level": "WARN"}
	delete(lines[0], "time")
	if len(lines[0]) != len(want) {
		t.Fatalf("unexpected summary fields: %v", lines[0])
	}
	for field, value := range want {
		if lines[0][field] != value {
			t.Errorf("summary %s = %v, want %v", field, lines[0][field], value)
		}
	}
}

func TestRefusalLogDefersSweepUntilFull(t *testing.T) {
	now := time.Unix(100, 0)
	server, logs, config := refusalFixture(t, func() time.Time { return now })
	first := refusalKey(t, 0)
	_, _ = config.PublicKeyCallback(nil, first)
	now = now.Add(time.Minute)
	_, _ = config.PublicKeyCallback(nil, refusalKey(t, 1))
	if len(server.refusals) != 2 {
		t.Fatal("swept expired entries below capacity")
	}
	_, _ = config.PublicKeyCallback(nil, first)
	if len(server.refusals) != 2 || len(refusalLines(t, logs)) != 3 {
		t.Fatal("expired fingerprint was not refreshed below capacity")
	}
}

type blockingRefusalWriter struct{ started, release chan struct{} }

func (w blockingRefusalWriter) Write(data []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(data), nil
}

func TestRefusalLogWriterDoesNotHoldMutex(t *testing.T) {
	server, _, config := refusalFixture(t, func() time.Time { return time.Unix(100, 0) })
	writer := blockingRefusalWriter{make(chan struct{}), make(chan struct{})}
	server.config.Logger = slog.New(slog.NewJSONHandler(writer, nil))
	key := signer(t).PublicKey()
	first, second := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(writer.release); <-first; <-second })
	go func() { _, _ = config.PublicKeyCallback(nil, key); close(first) }()
	<-writer.started
	go func() { _, _ = config.PublicKeyCallback(nil, key); close(second) }()
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("slow log writer blocked another handshake's rate-limit check")
	}
}

func TestRefusalLogConcurrentAttempts(t *testing.T) {
	_, logs, config := refusalFixture(t, func() time.Time { return time.Unix(100, 0) })
	key := signer(t).PublicKey()
	var workers sync.WaitGroup
	for range 64 {
		workers.Go(func() { _, _ = config.PublicKeyCallback(nil, key) })
	}
	workers.Wait()
	if got := len(refusalLines(t, logs)); got != 1 {
		t.Fatalf("concurrent attempts got %d refusal lines, want 1", got)
	}
}

func TestRevokedKeyLogsReasonAtProof(t *testing.T) {
	server, logs, config := refusalFixture(t, func() time.Time { return time.Unix(100, 0) })
	calls := 0
	server.config.Lookup = func(context.Context, ssh.PublicKey) (Identity, error) {
		calls++
		if calls == 1 {
			return Identity{Actor: "actor", CanAccess: func(string) bool { return true }}, nil
		}
		return Identity{}, &UnregisteredError{Revoked: true}
	}
	key := signer(t).PublicKey()
	if _, err := config.PublicKeyCallback(nil, key); err != nil || logs.Len() != 0 {
		t.Fatal("accepted key logged as refused", err)
	}
	if _, err := config.VerifiedPublicKeyCallback(nil, key, nil, ""); err == nil {
		t.Fatal("revoked proof accepted")
	}
	lines := refusalLines(t, logs)
	if len(lines) != 1 || lines[0]["reason"] != "revoked" || lines[0]["fingerprint"] != ssh.FingerprintSHA256(key) {
		t.Fatalf("revocation log: %v", lines)
	}
}

func TestScopeRefusalLogsRepositoryAndPeer(t *testing.T) {
	server, logs, _ := refusalFixture(t, func() time.Time { return time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC) })
	server.config.Lookup = func(context.Context, ssh.PublicKey) (Identity, error) {
		return Identity{Actor: "actor", CanAccess: func(string) bool { return false }}, nil
	}
	key := signer(t)
	scopeRefusalAttempts(t, server, key)
	lines := refusalLines(t, logs)
	if len(lines) != 1 || lines[0]["reason"] != "out of scope" || lines[0]["repository"] != "origin/team/widget" ||
		lines[0]["remote"] != "127.0.0.1:2222" || lines[0]["fingerprint"] != ssh.FingerprintSHA256(key.PublicKey()) || lines[0]["key_type"] != key.PublicKey().Type() {
		t.Fatalf("scope refusal log: %v", lines)
	}
}

func scopeRefusalAttempts(t *testing.T, server *Server, key ssh.Signer) {
	t.Helper()
	left, right := sshtest.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Handle(t.Context(), right) }()
	native, channels, requests, err := ssh.NewClientConn(left, "local:22", &ssh.ClientConfig{User: "git",
		Auth: []ssh.AuthMethod{ssh.PublicKeys(key)}, HostKeyCallback: ssh.FixedHostKey(server.config.Signer.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(native, channels, requests)
	defer func() { _ = client.Close(); <-done }()
	for range 2 {
		session, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		err = session.Run("git-upload-pack '/origin/team/widget.git'")
		_ = session.Close()
		if err == nil {
			t.Fatal("out of scope repository accepted")
		}
	}
}

func TestIdentityLookupFailureDoesNotLogKeyRefusal(t *testing.T) {
	server, logs, config := refusalFixture(t, func() time.Time { return time.Unix(100, 0) })
	server.config.Lookup = func(context.Context, ssh.PublicKey) (Identity, error) {
		return Identity{}, io.ErrUnexpectedEOF
	}
	if _, err := config.PublicKeyCallback(nil, signer(t).PublicKey()); err == nil || logs.Len() != 0 {
		t.Fatal("temporary lookup failure logged as key refusal", err, logs.String())
	}
}
