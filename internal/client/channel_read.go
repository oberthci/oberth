package client

import (
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"time"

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

func channelOutage(err error) bool {
	return restartretry.Transient(err) || errors.Is(err, context.DeadlineExceeded)
}
