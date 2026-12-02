//go:build ignore

// Command checkfixture prepares the shared command test binary for check shards.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/oberthci/oberth/internal/releaseverify/verifytest"
)

func main() {
	if err := build(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build() error {
	if len(os.Args) != 2 {
		return fmt.Errorf("usage: checkfixture DIRECTORY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	binary, flags, err := verifytest.Build(ctx, os.Args[1])
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]string{"binary": binary, "GOFLAGS": flags})
}
