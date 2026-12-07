// Package secretstore configures static account-scoped store access and delivers bounded secrets.
//
// Spec: docs/plans/c9-install-and-upgrade.md#invariants
package secretstore

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runtimeconfig"
)

const MaxValueBytes = model.MaxSecretValueBytes
const maxBody = 2 << 20

type Connection struct {
	URL        string
	ServerName string
	CA         []byte
	Transport  http.RoundTripper
	// RetryConnect tolerates delayed network policy admission for a fresh Pod.
	// Only TCP establishment retries; TLS and HTTP requests never do.
	RetryConnect bool
	// BeforeProbeCancel closes only the probe's forwarding peer before HTTP
	// cancellation. The address is its client-side local address; concurrent
	// requests on the same client must remain open.
	BeforeProbeCancel func(net.Addr)
}
type Client struct {
	http              *http.Client
	address           string
	beforeProbeCancel func(net.Addr)
}
type Request struct {
	Query  url.Values
	Method string
	Path   string
	Token  []byte
	Body   any
	Accept int
}

func New(c Connection) (*Client, error) {
	if !runtimeconfig.ValidStoreAddress(c.URL) {
		return nil, refuse("address", nil)
	}
	transport := c.Transport
	if transport == nil {
		roots := x509.NewCertPool()
		if c.ServerName == "" || !roots.AppendCertsFromPEM(c.CA) {
			return nil, refuse("trust", nil)
		}
		dial := storeDialer(c.RetryConnect, net.DefaultResolver.LookupIPAddr)
		transport = &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: c.ServerName}}
	}
	return &Client{address: strings.TrimSuffix(c.URL, "/"), beforeProbeCancel: c.BeforeProbeCancel, http: &http.Client{
		Transport: transport, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// JSON never returns a response body as a diagnostic: it may contain secrets.
func (c *Client) JSON(ctx context.Context, r Request, out any) (int, error) {
	if !validRequestPath(r.Path) {
		return 0, refuse("path", nil)
	}
	body, err := json.Marshal(r.Body)
	if err != nil {
		return 0, refuse("input", err)
	}
	defer clear(body)
	if len(body) > maxBody {
		return 0, refuse("limit", nil)
	}
	address := c.address + "/v1" + r.Path
	if len(r.Query) > 0 {
		address += "?" + r.Query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, address, bytes.NewReader(body))
	if err != nil {
		return 0, refuse("address", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if len(r.Token) > 0 {
		req.Header.Set("X-Vault-Token", string(r.Token))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, refuse("connect", ctxCause(ctx, err))
	}
	defer func() { _ = resp.Body.Close() }()
	if r.Path == brokerPath && resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get("Retry-After") == "1" {
		return resp.StatusCode, errBrokerCapacity
	}
	return decodeResponse(resp, out, r)
}

func decodeResponse(resp *http.Response, out any, request Request) (int, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	defer clear(raw)
	if err != nil {
		return resp.StatusCode, refuse("connect", err)
	}
	if len(raw) > maxBody {
		return resp.StatusCode, refuse("limit", err)
	}
	if resp.StatusCode == request.Accept {
		return resp.StatusCode, decodeAcceptedResponse(request.Method, raw)
	}
	if resp.StatusCode == http.StatusServiceUnavailable && sealedOutcome(request.Path, raw) {
		return resp.StatusCode, refuse("sealed", nil)
	}
	if resp.StatusCode >= 500 {
		return resp.StatusCode, refuse("connect", nil)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		problem := refuse("request", fmt.Errorf("HTTP %d", resp.StatusCode))
		if backupShareRejected(request.Path, resp.StatusCode, raw) {
			problem.ID = "backup-share-rejected"
		}
		return resp.StatusCode, problem
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return resp.StatusCode, refuse("response", nil)
	}
	return resp.StatusCode, nil
}

func decodeAcceptedResponse(method string, raw []byte) error {
	if method != "LIST" {
		return nil
	}
	// An empty LIST has this error-free envelope. A routing failure also
	// uses 404, so status alone cannot establish absence.
	var compact bytes.Buffer
	defer func() { clear(compact.Bytes()) }()
	if json.Compact(&compact, raw) != nil || !bytes.Equal(compact.Bytes(), []byte(`{"errors":[]}`)) {
		return refuse("response", nil)
	}
	return nil
}

func ctxCause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
func (c *Client) Close() { c.http.CloseIdleConnections() }
func refuse(code string, cause error) *publicerr.Error {
	if code == "connect" && cause != nil && !publicerr.Temporary(cause) {
		return publicerr.Dependency("Secret store", cause)
	}
	message, known := refusalCatalogue()[code]
	if !known {
		return publicerr.New(publicerr.Invariant, "Secret store failure is unknown.", "Report the operation and server diagnostics as an Oberth bug.", cause)
	}
	reason, remedy := message[0], message[1]
	e := publicerr.New(refusalKind(code), reason, remedy, cause)
	switch code {
	case "sealed", "configuration", "response", "request", "drift", "address", "trust", "token", "input", "limit", "delivery", "backup-unfinished", "backup-pending", "backup-receipt", "backup-setup", "backup-root-disabled":
		e = e.WithOwner(publicerr.OwnerOperator)
	}
	return e
}

func refusalKind(code string) publicerr.Code {
	switch code {
	case "sealed", "configuration", "connect", "broker", "response", "snapshot-lost", "snapshot-deadline":
		return publicerr.Unavailable
	default:
		return publicerr.InvalidInput
	}
}

func sealedOutcome(path string, raw []byte) bool {
	return path == brokerPath || sealedResponse(raw)
}

func validRequestPath(path string) bool {
	if strings.ContainsAny(path, "?#\\\x00") || strings.Contains(path, "..") || !strings.HasPrefix(path, "/") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." {
			return false
		}
	}
	return true
}

func sealedResponse(raw []byte) bool {
	var response struct {
		Errors []string
		Sealed bool
	}
	if json.Unmarshal(raw, &response) != nil {
		return false
	}
	if response.Sealed {
		return true
	}
	for _, message := range response.Errors {
		if message == "Vault is sealed" || message == "OpenBao is sealed" {
			return true
		}
	}
	return false
}
