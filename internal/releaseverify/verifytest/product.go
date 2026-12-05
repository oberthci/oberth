package verifytest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Product returns this check's CLI, or builds a private standalone CLI.
func Product(ctx context.Context, root, directory string) (string, error) {
	if binary := os.Getenv("OBERTH_CLI"); binary != "" {
		_, err := os.Stat(binary)
		return binary, err
	}
	return buildProduct(ctx, root, directory)
}

func buildProduct(ctx context.Context, root, directory string) (string, error) {
	directory, err := os.MkdirTemp(directory, "product-")
	if err != nil {
		return "", err
	}
	binary := filepath.Join(directory, "oberth")
	command := exec.CommandContext(ctx, "go", "build", "-p=1", "-o", binary, "./cmd/oberth")
	command.Dir = root
	command.WaitDelay = 5 * time.Second
	if output, err := command.CombinedOutput(); err != nil {
		return "", fmt.Errorf("compile product: %w: %s", err, output)
	}
	return binary, os.Chmod(binary, 0555)
}
