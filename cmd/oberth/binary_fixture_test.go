package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/releaseverify/verifytest"
)

//nolint:gochecknoglobals // Tests share one immutable executable for the package run.
var cliBinary struct {
	holdOnce        sync.Once
	holdPath        string
	holdErr         error
	directory, path string
	err             error
}

func TestMain(m *testing.M) {
	flag.Parse()
	// Inventory discovery runs in a separate process before each shard.
	if flag.Lookup("test.list").Value.String() != "" {
		os.Exit(m.Run())
	}
	os.Exit(verifytest.WithKey(commandTests{m}))
}

type commandTests struct{ *testing.M }

func (m commandTests) Run() int {
	// Build after the signing fixture forwards caller overlays, before test timing.
	buildCommandFixture()
	code := 1
	if cliBinary.err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "prepare command fixture:", cliBinary.err)
	} else {
		code = m.M.Run()
	}
	if cliBinary.directory != "" {
		if err := os.RemoveAll(cliBinary.directory); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, "remove command fixture:", err)
			code = 1
		}
	}
	return code
}

func composeBinary(t *testing.T) string {
	t.Helper()
	return cliBinary.path
}

func buildCommandFixture() {
	cliBinary.directory, cliBinary.err = os.MkdirTemp(os.Getenv("GOTMPDIR"), "oberth-cli-test-")
	if cliBinary.err != nil {
		return
	}
	var probe sync.WaitGroup
	defer probe.Wait()
	if whoamiProbeSelected() {
		probe.Go(func() { buildWhoamiProbe(cliBinary.directory) })
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cliBinary.path, cliBinary.err = verifytest.Product(ctx, filepath.Join("..", ".."), cliBinary.directory)
	if cliBinary.err == nil {
		// Re-executed test processes share this product too.
		cliBinary.err = os.Setenv("OBERTH_CLI", cliBinary.path)
	}
}
