package gitcache

import (
	"context"
	"strings"
)

// Registration scopes live in the evidence owner even before a store exists.
// Their versions fence a lookup without holding a lock over transport setup.
type registrationState struct {
	generation uint64
	active     uint64
}

func registrationScopes(repo string) [4]string {
	upstream, rest, found := strings.Cut(repo, "/")
	organization, _, _ := strings.Cut(rest, "/")
	if !found {
		return [4]string{"", upstream, upstream + "/", repo}
	}
	return [4]string{"", upstream, repo[:len(upstream)+1+len(organization)], repo}
}

// registrationMatches requires answers.mu. Registration receipts invalidate
// lookups captured before the mutation, including an address ABA.
func (c *Cache) registrationMatches(r Remote) bool {
	for i, scope := range registrationScopes(r.repository) {
		s := c.answers.registrations[scope]
		if s.active != 0 || s.generation != r.registration[i] {
			return false
		}
	}
	return true
}

func (c *Cache) lookupRegistration(ctx context.Context, repo string) (Remote, error) {
	r := Remote{repository: repo}
	c.answers.mu.Lock()
	for i, scope := range registrationScopes(repo) {
		r.registration[i] = c.answers.registrations[scope].generation
	}
	current := c.registrationMatches(r)
	c.answers.mu.Unlock()
	if !current {
		return r, superseded()
	}
	remote, err := c.config.Upstream(ctx, repo)
	if err != nil {
		return r, err
	}
	remote.repository, remote.registration = repo, r.registration
	c.answers.mu.Lock()
	current = c.registrationMatches(remote)
	c.answers.mu.Unlock()
	if !current {
		return remote, superseded()
	}
	return remote, nil
}

func (c *Cache) registrationBoundary(scope string, starting bool) {
	c.answers.mu.Lock()
	defer c.answers.mu.Unlock()
	s := c.answers.registrations[scope]
	s.generation++
	if starting {
		s.active++
	} else {
		s.active--
	}
	c.answers.registrations[scope] = s
}
