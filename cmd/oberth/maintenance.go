package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"
)

func (h *health) retainEvents(ctx context.Context, retain func(context.Context, time.Time, time.Time) error, out io.Writer) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-h.readySignal:
	}
	ticks, stop := h.clock.Ticker(5 * time.Minute)
	defer func() { stop() }()
	first := true
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticks:
			now := h.clock.Now()
			h.maintenanceFailure("retention", retain(ctx, now.Add(-30*24*time.Hour), now.Add(-24*time.Hour)), out)
			if first {
				stop()
				ticks, stop = h.clock.Ticker(24 * time.Hour)
				first = false
			}
		}
	}
}
func (c *composition) maintainCache(ctx context.Context) error {
	logger := slog.New(slog.NewTextHandler(c.diagnostic, nil))
	ticks, stop := c.clock.Ticker(time.Hour)
	defer stop()
	ready := c.health.readySignal
	var retention <-chan struct{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case notice := <-c.cacheNotices:
			logger.Info("Git cache observation", "reason", notice.reason, "detail", notice.detail)
		case <-ready:
			ready = nil
			if c.logs != nil {
				retention = c.logs.RetentionNeeded()
			}
			c.retainLogs(ctx)
		case <-retention:
			c.retainLogs(ctx)
		case <-ticks:
			c.health.maintenanceFailure("cache", c.cacheGC(ctx), c.diagnostic)
			if ready == nil {
				c.retainLogs(ctx)
			}
		}
	}
}

func (c *composition) retainLogs(ctx context.Context) {
	if c.logs != nil {
		c.health.maintenanceFailure("logs", c.logs.EnforceRetention(ctx), c.diagnostic)
	}
}

// Each failed pass is observable without ending the owning lifetime. Log and
// Git maintenance failures retain separate health counters and diagnostics.
func (h *health) maintenanceFailure(kind string, err error, out io.Writer) {
	if err == nil {
		return
	}
	h.mu.Lock()
	switch kind {
	case "logs":
		h.logRetentionFailures++
	case "retention":
		h.retentionFailures++
	default:
		h.cacheFailures++
	}
	h.mu.Unlock()
	m := serverMessages()[kind]
	_, _ = fmt.Fprintf(out, "%s %s Detail: %q\n", m[0], m[1], err)
}
