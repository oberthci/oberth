package secretstore

import (
	"context"
	"errors"
	"math/rand/v2"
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
	var notice *restartretry.Notice
	defer func() { notice.Stop() }()
	notify := func() {
		if notice == nil {
			notice = restartretry.NewNotice(2*time.Second, c.diagnostic, "Server is not answering; trying again for up to 120 s.")
		}
	}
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
		request := Request{Method: "POST", Path: brokerPath, Token: jwt, Body: BrokerRequest{Path: path}, Accept: http.StatusNotFound}
		_, failure := c.brokerJSON(ctx, request, &response, notify)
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

func (c *Client) brokerJSON(ctx context.Context, request Request, out *BrokerResponse, notify func()) (int, error) {
	backoff := time.Second
	for {
		status, err := c.JSON(ctx, request, out)
		refused := restartretry.RefusedDial(err)
		if !errors.Is(err, errBrokerCapacity) && !refused {
			return status, err
		}
		if refused {
			notify()
		}
		// Spread a restarted population while respecting the broker's one-second
		// Retry-After floor and the existing four-second backoff ceiling.
		delay := max(time.Second, backoff/2+time.Duration(rand.Int64N(int64(backoff/2))))
		if err := restartretry.Wait(ctx, delay); err != nil {
			return status, refuse("broker", err)
		}
		backoff = min(backoff*2, 4*time.Second)
	}
}
