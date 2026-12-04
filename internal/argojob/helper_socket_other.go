//go:build !linux

package argojob

import (
	"context"
	"fmt"
	"net"
)

func bindHoldSocket(_ context.Context, _ string) (net.Listener, error) {
	return nil, fmt.Errorf("hold socket requires Linux")
}
