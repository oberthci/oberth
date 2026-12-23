//go:build !linux

package gitcache

import (
	"context"
	"os"
	"os/exec"
)

func runOwned(_ context.Context, _ *exec.Cmd) error { return refuse("process platform") }

func runDirectGit(_ context.Context, _ *exec.Cmd) error { return refuse("process platform") }

func configureOwnedCommand(*exec.Cmd) {}
func claimRoot(*os.File) error        { return refuse("process platform") }
func releaseRoot(file *os.File) error { return file.Close() }
