package main

import (
	"os/exec"
	"sync"
	"testing"
)

func TestBackupSizeRefusalWithConcurrentProcessStarts(t *testing.T) {
	var workers sync.WaitGroup
	stop := make(chan struct{})
	ready := make(chan struct{}, 4)
	for range 4 {
		workers.Go(func() {
			ready <- struct{}{}
			for {
				select {
				case <-stop:
					return
				default:
					if err := exec.CommandContext(t.Context(), "/usr/bin/true").Run(); err != nil {
						if t.Context().Err() == nil {
							t.Error(err)
						}
						return
					}
				}
			}
		})
	}
	t.Cleanup(func() { close(stop); workers.Wait() })
	for range 4 {
		<-ready
	}
	t.Run("backup", TestBackupSizeRefusalAndRaisedBoundRoundTrip)
}
