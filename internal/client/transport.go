package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/clientcert"
)

func transport(o Options) (*http.Transport, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.CAFile != "" {
		data, err := readFile(o.CAFile, false)
		if err != nil {
			return nil, err
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(data) {
			return nil, fileFailure(o.CAFile, "trust", nil)
		}
	}
	if (o.ClientCert == "") != (o.ClientKey == "") {
		return nil, fileFailure(o.ClientCert+" "+o.ClientKey, "pair", nil)
	}
	if o.ClientCert != "" {
		config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			cert, err := readFile(o.ClientCert, false)
			if err != nil {
				return nil, err
			}
			key, err := ReadPrivate(o.ClientKey)
			if err != nil {
				return nil, err
			}
			pair, err := tls.X509KeyPair(cert, key)
			if err != nil {
				return nil, fileFailure(o.ClientCert+" "+o.ClientKey, "pair", err)
			}
			return &pair, nil
		}
	}
	return &http.Transport{TLSClientConfig: config, DialContext: DialContext, TLSHandshakeTimeout: 5 * time.Second}, nil
}

func (c *Client) request(ctx context.Context, body []byte) (*http.Response, error) {
	var request apicontract.MCPRequest
	if json.Unmarshal(body, &request) != nil {
		return nil, failure("reply", nil)
	}
	var err error
	request.Params, err = apicontract.WithClientMetadata(request.Params)
	if err != nil {
		return nil, failure("reply", err)
	}
	body, err = json.Marshal(request)
	if err != nil {
		return nil, failure("reply", err)
	}
	return c.send(ctx, http.MethodPost, body, nil)
}

func (c *Client) send(ctx context.Context, method string, body []byte, headers http.Header) (*http.Response, error) {
	if method != http.MethodPost {
		return c.sendHTTP(ctx, method, body, headers)
	}
	var wire rpcRequest
	if json.Unmarshal(body, &wire) != nil {
		return nil, failure("reply", nil)
	}
	if c.bookAgent {
		return c.sendBridgeRPC(ctx, wire, headers)
	}
	if c.channelAgent {
		return c.sendChannelRPC(ctx, wire, headers)
	}
	return c.sendWire(ctx, bridgeWire{rpcRequest: wire, headers: headers})
}

// bridgeWire is one request, the lease it uses and whether it books that lease.
type bridgeWire struct {
	rpcRequest
	headers http.Header
	lease   bridgeLease
	book    bool
}

func (c *Client) sendWire(ctx context.Context, wire bridgeWire) (*http.Response, error) {
	lease := wire.lease
	by := attribution{session: c.leaseSession, label: os.Getenv("OBERTH_AGENT")}
	footer := ctx.Value(footerPollKey{}) == true
	if footer {
		by.session = ""
	}
	if c.bookAgent || c.channelAgent {
		by.label = c.bridgeAgent
		if lease.child {
			by.label = lease.label
		}
		if wire.book {
			by.booking = &c.bookingIssue
			by.group = c.agentGroup
			if c.channelAgent {
				by.source = "channel"
			}
		}
		if footer {
			by.label = ""
		}
	}
	wire.Params = attributedParams(ctx, wire.Params, by)
	body, _ := json.Marshal(wire.rpcRequest)
	wireHeaders := wire.Headers()
	for name, values := range wire.headers {
		wireHeaders[name] = values
	}
	// Discovery books the lease. Observers and unknown calls without a lease
	// reach the server with their normal RPC semantics.
	if lease.token != "" {
		wireHeaders.Set(apicontract.AgentLeaseHeader, lease.token)
	}
	return c.sendHTTP(ctx, http.MethodPost, body, wireHeaders)
}

func (c *Client) sendHTTP(ctx context.Context, method string, body []byte, headers http.Header) (*http.Response, error) {
	if len(body) > apicontract.RequestBytes {
		return nil, failure("request_size", nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, failure("url", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for name, values := range headers {
		req.Header[name] = append([]string(nil), values...)
	}
	return c.authenticatedRequest(req)
}

func (c *Client) authenticatedRequest(req *http.Request) (*http.Response, error) {
	if err := c.refreshIdentity(); err != nil {
		return nil, err
	}
	if c.tokenFile != "" {
		token, readErr := ReadPrivate(c.tokenFile)
		if readErr != nil {
			return nil, readErr
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	if err := req.Context().Err(); err != nil {
		return nil, failure(failureClass(err), err)
	}
	return c.sendCommandWork(req)
}

// Refresh a changed client identity without discarding connections on ordinary reads.
func (c *Client) refreshIdentity() error {
	if c.certificate == "" {
		return nil
	}
	data, err := ReadPublic(c.certificate)
	if err != nil {
		return err
	}
	leaf, err := clientcert.ParseCertificate(data)
	if err != nil {
		return fileFailure(c.certificate, "pair", err)
	}
	now := c.now()
	if err := certificateTime(leaf, now); err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	c.identityMu.Lock()
	if digest != c.identityDigest {
		c.http.CloseIdleConnections()
		c.identityDigest = digest
	}
	notice := c.expiryNotice(leaf.NotAfter, now)
	c.identityMu.Unlock()
	if notice != "" {
		// A failed diagnostic write never fails the request.
		_, _ = fmt.Fprintln(c.diagnostic, notice)
	}
	return nil
}
