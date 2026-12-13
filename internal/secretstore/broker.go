package secretstore

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/oberthci/oberth/internal/restartretry"
)

const brokerPath = "/oberth/step-secret"
const BrokerPath = "/v1" + brokerPath

// BrokerOutcomeHeader carries a fixed diagnosis, never store response prose.
const BrokerOutcomeHeader = "X-Oberth-Secret-Outcome"

const BrokerIdentityReason = "Native identity lookup was refused."
const BrokerIdentityRemedy = "Ask the operator to repair Workflow read access, API trust and native client configuration before rerunning."

var errBrokerCapacity = errors.New("secret delivery capacity unavailable")
var errBrokerMissing = errors.New("secret delivery value absent")

type BrokerRequest struct {
	Path string `json:"path"`
}
type BrokerResponse struct {
	Value []byte `json:"value"`
}

func (c *Client) fetchBroker(ctx context.Context, jwt []byte, paths []string) (values map[string][]byte, err error) {
	// This is transport backpressure, bounded by the step's deadline and by
	// one hundred twenty seconds even when the caller supplies no deadline.
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	if err = checkPaths(paths); err != nil {
		return nil, err
	}
	values = map[string][]byte{}
	defer func() {
		if err != nil {
			for _, v := range values {
				clear(v)
			}
			values = nil
		}
	}()
	for _, path := range paths {
		var response BrokerResponse
		_, failure := c.brokerJSON(ctx, jwt, path, &response)
		if errors.Is(failure, errBrokerMissing) {
			return values, missingValue(path)
		}
		if failure != nil {
			return values, failure
		}
		if response.Value == nil {
			return values, refuse("response", nil)
		}
		if len(response.Value) > MaxValueBytes {
			clear(response.Value)
			return values, refuse("limit", nil)
		}
		values[path] = response.Value
	}
	return values, nil
}

func brokerResponseFailure(resp *http.Response) error {
	if resp.StatusCode == http.StatusBadGateway && resp.Header.Get(BrokerOutcomeHeader) == "identity" {
		return refuse("broker-identity", nil)
	}
	if resp.StatusCode == http.StatusForbidden && resp.Header.Get(BrokerOutcomeHeader) == "denied" {
		return refuse("broker-access", nil)
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		switch resp.Header.Get(BrokerOutcomeHeader) {
		case "capacity":
			return errBrokerCapacity
		case "sealed":
			return refuse("sealed", nil)
		}
	}
	if resp.StatusCode == http.StatusNotFound && resp.Header.Get(BrokerOutcomeHeader) == "missing" {
		return errBrokerMissing
	}
	return refuse("broker", nil)
}

func (c *Client) brokerJSON(ctx context.Context, jwt []byte, path string, out *BrokerResponse) (int, error) {
	backoff := time.Second
	for {
		status, err := c.JSON(ctx, Request{Method: "POST", Path: brokerPath, Token: jwt, Body: BrokerRequest{Path: path}, Accept: http.StatusNotFound}, out)
		if !errors.Is(err, errBrokerCapacity) && !restartretry.RefusedDial(err) {
			return status, err
		}
		if err := restartretry.Wait(ctx, backoff); err != nil {
			return status, refuse("broker", err)
		}
		backoff = min(backoff*2, 4*time.Second)
	}
}
