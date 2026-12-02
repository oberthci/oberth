package store

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// A panic in singleflight happens outside the request goroutine. Exercise that
// process boundary so a removed recovery becomes a named assertion failure.
func TestSharedReadPanicCannotTerminateRequestProcess(t *testing.T) {
	for _, name := range []string{"TestSharedStoreReadPanicReturnsErrorToAllJoiners", "TestCatalogueReaderPanicReturnsError"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+name+"$", "-test.timeout=20s")
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("shared read panic terminated the request process: %v\n%s", err, output)
			}
		})
	}
}
