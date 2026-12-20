package installer

import "context"

// actionContext follows its caller only until the native action returns. The
// native upgrade watches its context in a goroutine of its own. If that goroutine
// starts after a finished upgrade, it must not see the caller's later
// cancellation: it would mark the deployed revision as failed. A cluster client
// bound to the same caller refuses that write; other release stores accept it.
type actionContext struct {
	context.Context
	done chan struct{}
}

func newActionContext(caller context.Context) (actionContext, func() bool) {
	ctx := actionContext{Context: caller, done: make(chan struct{})}
	return ctx, context.AfterFunc(caller, func() { close(ctx.done) })
}

func (c actionContext) Done() <-chan struct{} { return c.done }

func (c actionContext) Err() error {
	select {
	case <-c.done:
		return c.Context.Err()
	default:
		return nil
	}
}
