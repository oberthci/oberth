package restartretry

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// Notice prints once while a refused connection is pending. Stop joins a fired
// timer before the caller writes its result or releases the diagnostic writer.
type Notice struct {
	once  sync.Once
	timer *time.Timer
	done  chan struct{}
	out   io.Writer
	line  string
	err   error
}

func NewNotice(delay time.Duration, out io.Writer, line string) *Notice {
	n := &Notice{done: make(chan struct{}), out: out, line: line}
	n.timer = time.AfterFunc(delay, func() {
		defer close(n.done)
		_ = n.Show()
	})
	return n
}

// Show also lets an injected caller clock announce a completed wait.
func (n *Notice) Show() error {
	n.once.Do(func() {
		if n.out != nil {
			_, n.err = fmt.Fprintln(n.out, n.line)
		}
	})
	return n.err
}

func (n *Notice) Stop() {
	if n == nil {
		return
	}
	if n.timer.Stop() {
		close(n.done)
	}
	<-n.done
}
