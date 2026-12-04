//go:build !linux

package argojob

import (
	"fmt"
	"net"
)

func holdPeerProcess(net.Conn) (holdProcess, error) {
	return holdProcess{}, fmt.Errorf("hold peer credentials require Linux")
}

func holdProcessIdentity(int32) (holdProcess, error) {
	return holdProcess{}, fmt.Errorf("hold process identity requires Linux")
}
