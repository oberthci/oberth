package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Repository IDs are never reused. Separate storage cannot collide with named
// upstream identities, and removal/re-registration cannot inherit a deploy key.
func (a serverAdministration) repositoryKeyPath(id int64) string {
	return filepath.Join(filepath.Dir(a.owner.c.config.DatabaseFile), "repository-identities", strconv.FormatInt(id, 10), "id_ed25519")
}

func (a serverAdministration) repositoryIdentityPath(r stateport.Repository, u stateport.Upstream) (string, string, error) {
	if r.ID > 0 {
		path := a.repositoryKeyPath(r.ID)
		if _, err := os.Lstat(path); err == nil {
			return path, "repository", nil
		} else if !os.IsNotExist(err) {
			return "", "", err
		}
	}
	path := filepath.Join(a.identityDirectory(u.KeyName), "id_ed25519")
	if _, err := os.Lstat(path); os.IsNotExist(err) && u.KeyName == "shared" {
		path = a.owner.c.config.Files.ForgeKey
	}
	return path, "upstream", nil
}

func (a serverAdministration) RepositoryIdentity(ctx context.Context, r stateport.Repository, operation string) (apicontract.RepositoryIdentity, error) {
	if operation != "" && operation != "show" {
		if r.ID <= 0 {
			return apicontract.RepositoryIdentity{}, serverProblem("config", "repository identity is missing", nil)
		}
		err := a.owner.cache.RegistrationChange(ctx, r.Canonical, func() error {
			return a.changeRepositoryKey(ctx, r, operation)
		})
		if err != nil {
			return apicontract.RepositoryIdentity{}, err
		}
	}
	u, err := a.owner.c.store.Upstream(ctx, r.Upstream)
	if err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	path, source, err := a.repositoryIdentityPath(r, u)
	if err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	identity, err := a.publicIdentityPath(ctx, source, path)
	// A never-probed upstream has no key yet. Reads must not generate one.
	if operation == "" && os.IsNotExist(err) {
		return apicontract.RepositoryIdentity{Source: source}, nil
	}
	if err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	out := apicontract.RepositoryIdentity{Source: source, Fingerprint: identity.Fingerprint}
	if operation != "" {
		out.PublicKey = identity.PublicKey
		out.Remedy = "Add as a deploy key with write access, then rerun the repo add command."
	}
	return out, nil
}

func (a serverAdministration) removeRepositoryKey(id int64) error {
	path := a.repositoryKeyPath(id)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (a serverAdministration) changeRepositoryKey(ctx context.Context, r stateport.Repository, operation string) error {
	current, err := a.owner.c.store.Repository(ctx, r.Canonical, nil)
	if err != nil {
		return err
	}
	if current.ID != r.ID {
		return publicerr.New(publicerr.Conflict, "Repository registration changed.", "List repositories and retry with the current registration.", nil)
	}
	path := a.repositoryKeyPath(r.ID)
	switch operation {
	case "create", "rotate":
		if operation == "create" {
			if _, err := os.Lstat(path); err == nil {
				return checkServerState(path, false)
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return generateServerKey(path)
	case "remove":
		return a.removeRepositoryKey(r.ID)
	}
	return serverProblem("config", "repository key action is invalid", nil)
}
