package gitcache_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
)

// Git keeps its side open until it has indexed the pack, which can take far
// longer than the server needs to send it. That is not a failed fetch.
func TestUploadToleratesAClientThatClosesLate(t *testing.T) {
	t.Parallel()
	f := gittest.New(t)
	c := reviewNew(t, reviewConfig(t, f))
	if err := c.Init(t.Context(), gittest.Repository); err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimSpace(f.Git(t, f.Bare, "rev-parse", "refs/heads/main"))
	line := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	input, client := io.Pipe()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_, _ = io.WriteString(client, line("want "+commit+"\n")+"0000"+line("done\n"))
		time.Sleep(8 * time.Second) //nolint:forbidigo // Longer than the native wait after exit.
		_ = client.Close()
	}()
	var out bytes.Buffer
	err := c.Upload(t.Context(), gittest.Repository, gitcache.ServiceIO{Input: input, Output: &out})
	if err != nil || !strings.Contains(out.String(), "PACK") {
		t.Fatal("a client that closes late failed its fetch", err, out.Len())
	}
	select {
	case <-closed:
		t.Fatal("the server waited for the client to close")
	default:
	}
}
