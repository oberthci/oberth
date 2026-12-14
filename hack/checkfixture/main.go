//go:build ignore

// Command checkfixture prepares the shared command test binary for check shards.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/releaseverify/verifytest"
	"github.com/oberthci/oberth/pkg/argoworkflow/controllertest"
)

func main() {
	if err := build(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if len(os.Args) == 3 && os.Args[1] == "--controller" {
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		binary, err := controllertest.Prepare(ctx, os.Args[2])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"binary": binary})
	}
	if len(os.Args) != 2 {
		return fmt.Errorf("usage: checkfixture DIRECTORY")
	}
	binary, flags, err := verifytest.Build(ctx, os.Args[1])
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]string{"binary": binary, "GOFLAGS": flags})
}
