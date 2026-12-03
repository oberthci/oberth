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

func (a serverAdministration) repositoryIdentityPath(ctx context.Context, r stateport.Repository, u stateport.Upstream) (string, string, error) {
	a.owner.repoKeyMu.Lock()
	defer a.owner.repoKeyMu.Unlock()
	if r.ID > 0 {
		path := a.repositoryKeyPath(r.ID)
		fingerprint, err := a.owner.c.store.RepositorySSHKey(ctx, r.ID)
		if err != nil {
			return "", "", err
		}
		if fingerprint != "" {
			return path, fingerprint, nil
		}
		if _, err := os.Lstat(path); err == nil {
			// Keys created before fingerprint receipts are adopted once, after
			// the same private-file and key checks used for recorded identities.
			identity, err := a.publicIdentityPath(ctx, "repository", path)
			if err != nil {
				return "", "", err
			}
			if err := a.owner.c.store.SetRepositorySSHKey(ctx, r.ID, identity.Fingerprint); err != nil {
				return "", "", err
			}
			return path, identity.Fingerprint, nil
		} else if !os.IsNotExist(err) {
			return "", "", err
		}
	}
	path := filepath.Join(a.identityDirectory(u.KeyName), "id_ed25519")
	if _, err := os.Lstat(path); os.IsNotExist(err) && u.KeyName == "shared" {
		path = a.owner.c.config.Files.ForgeKey
	}
	return path, "", nil
}

func repositoryKeyMismatch() error {
	return publicerr.New(publicerr.Conflict, "Repository key state differs.", "Rotate or remove the repository key, then verify forge access.", nil)
}

func (a serverAdministration) publicRepositoryIdentity(ctx context.Context, path, fingerprint string) (apicontract.PublicIdentity, error) {
	source := "upstream"
	if fingerprint != "" {
		source = "repository"
	}
	identity, err := a.publicIdentityPath(ctx, source, path)
	identity.Name = source
	if fingerprint != "" && os.IsNotExist(err) {
		return identity, repositoryKeyMismatch()
	}
	if err == nil && fingerprint != "" && identity.Fingerprint != fingerprint {
		return identity, repositoryKeyMismatch()
	}
	return identity, err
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
	path, fingerprint, err := a.repositoryIdentityPath(ctx, r, u)
	if err != nil {
		return apicontract.RepositoryIdentity{}, err
	}
	identity, err := a.publicRepositoryIdentity(ctx, path, fingerprint)
	source := identity.Name
	// A never-probed upstream has no key yet. Reads must not generate one.
	if operation == "" && fingerprint == "" && os.IsNotExist(err) {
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
	a.owner.repoKeyMu.Lock()
	defer a.owner.repoKeyMu.Unlock()
	current, err := a.owner.c.store.Repository(ctx, r.Canonical, nil)
	if err != nil {
		return err
	}
	if current.ID != r.ID {
		return publicerr.New(publicerr.Conflict, "Repository registration changed.", "List repositories and retry with the current registration.", nil)
	}
	switch operation {
	case "create":
		return a.createRepositoryKey(ctx, current)
	case "rotate":
		return a.generateRepositoryKey(ctx, current)
	case "remove":
		if err := a.removeRepositoryKey(r.ID); err != nil {
			return err
		}
		return a.owner.c.store.SetRepositorySSHKey(ctx, r.ID, "")
	}
	return serverProblem("config", "repository key action is invalid", nil)
}

func (a serverAdministration) createRepositoryKey(ctx context.Context, r stateport.Repository) error {
	path := a.repositoryKeyPath(r.ID)
	fingerprint, err := a.owner.c.store.RepositorySSHKey(ctx, r.ID)
	if err != nil {
		return err
	}
	if fingerprint != "" {
		_, err := a.publicRepositoryIdentity(ctx, path, fingerprint)
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return a.recordRepositoryKey(ctx, r)
	} else if !os.IsNotExist(err) {
		return err
	}
	return a.generateRepositoryKey(ctx, r)
}

func (a serverAdministration) generateRepositoryKey(ctx context.Context, r stateport.Repository) error {
	path := a.repositoryKeyPath(r.ID)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := generateServerKey(path); err != nil {
		return err
	}
	return a.recordRepositoryKey(ctx, r)
}

func (a serverAdministration) recordRepositoryKey(ctx context.Context, r stateport.Repository) error {
	identity, err := a.publicIdentityPath(ctx, "repository", a.repositoryKeyPath(r.ID))
	if err != nil {
		return err
	}
	return a.owner.c.store.SetRepositorySSHKey(ctx, r.ID, identity.Fingerprint)
}
