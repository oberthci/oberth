//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/gitcache/gittest"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestDefaultAssistCheckoutDoesNotCloneUnknownLocalState(t *testing.T) {
	f := gittest.New(t)
	root := filepath.Join(f.Root, "cache")
	c, err := gitcache.New(t.Context(), gitcache.Config{Root: root, Scratch: filepath.Join(f.Root, "scratch"), Binary: f.Binary,
		Upstream: func(context.Context, string) (gitcache.Remote, error) {
			return gitcache.Remote{URL: f.Bare, RepositoryID: 1, DefaultBranch: "refs/heads/main"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	s := cacheSource{&serverOwners{cache: c}}
	ref := sourcecontract.Ref{Name: "refs/heads/topic", ObjectSHA: f.Commit, CommitSHA: f.Commit}
	if _, err := s.Checkout(t.Context(), gittest.Repository, ref); err == nil {
		t.Fatal("an exact checkout fetched unknown local state")
	}
	if _, err := os.Stat(filepath.Join(root, "origin", "team", "widget.git", "HEAD")); !os.IsNotExist(err) {
		t.Fatal("an exact checkout initialized the repository", err)
	}
	head, err := s.Checkout(t.Context(), gittest.Repository, sourcecontract.Ref{})
	ref.Name = "refs/heads/main"
	if err != nil || head.Ref != ref || head.DefaultBranch != ref {
		t.Fatal("explicit default checkout lost its fresh lookup", head, err)
	}
}
