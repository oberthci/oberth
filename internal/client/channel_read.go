package client

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/restartretry"
)

// A channel owns reads for as long as its host keeps stdin open. Individual
// transport allowances may expire; the durable cursor belongs to the channel.
func (b *bridge) channelRead(read func() error) error {
	for {
		if err := b.backgroundCtx.Err(); err != nil {
			return err
		}
		err := read()
		if stopped := b.backgroundCtx.Err(); stopped != nil {
			return stopped
		}
		if !channelOutage(err) {
			return err
		}
		// The request already exhausted its existing reconnect backoff. Pace the
		// next read without renewing any operation or creating a retained Task.
		if err := b.client.wait(b.backgroundCtx, time.Second); err != nil {
			return err
		}
	}
}

func (c *Client) readChannelIdentity(config BridgeConfig) ([4][32]byte, error) {
	var out [4][32]byte
	identity, err := c.taskIdentity()
	if err != nil {
		return out, err
	}
	copy(out[:3], identity[:])
	dir, err := ProfileDir(config.Base, config.Profile)
	if err != nil {
		return out, err
	}
	data, err := ReadPublic(filepath.Join(dir, "installation.json"))
	if err != nil {
		return out, err
	}
	out[3] = sha256.Sum256(data)
	return out, nil
}

func (c *Client) pinChannelIdentity(config BridgeConfig) error {
	identity, err := c.readChannelIdentity(config)
	if err != nil {
		return err
	}
	c.channelIdentity = func() error {
		current, err := c.readChannelIdentity(config)
		if err != nil {
			return err
		}
		if current != identity {
			return failure("profile", nil)
		}
		return nil
	}
	return nil
}

// channelRestart preserves an explicit handover decision after a read budget
// expires, while keeping the original public refusal available to diagnostics.
type channelRestart struct{ cause error }

func (e *channelRestart) Error() string { return e.cause.Error() }
func (e *channelRestart) Unwrap() error { return e.cause }

func channelRestartFailure(data []byte, refused bool) error {
	if !refused {
		data, _, _, _ = apicontract.ToolPayload(data)
	}
	problem, valid := resultRefusal(data)
	if !valid {
		return failure("reply", nil)
	}
	if problem.Code() != publicerr.Unavailable {
		return problem
	}
	return &channelRestart{cause: problem}
}

func channelOutage(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var restarting *channelRestart
	var timeout net.Error
	return errors.As(err, &restarting) || restartretry.Transient(err) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &timeout) && timeout.Timeout() || networkAway(err)
}

// A host without a route, such as a laptop between networks, waits for one.
func networkAway(err error) bool {
	return errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETDOWN)
}
