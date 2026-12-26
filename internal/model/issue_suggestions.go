package model

import (
	"cmp"
	"maps"
	"slices"
	"strings"
)

type IssueSuggestions struct {
	Labels []string `json:"labels"`
	Agents []string `json:"agents"`
	Repos  []string `json:"repos"`
}

type IssueSuggestionSet struct {
	labels        map[string]int
	agents, repos map[string]bool
}

func NewIssueSuggestionSet() IssueSuggestionSet {
	return IssueSuggestionSet{labels: map[string]int{}, agents: map[string]bool{}, repos: map[string]bool{}}
}

func (s IssueSuggestionSet) Add(view, repo string, labels []string, agents ...string) {
	if issueViewRank(view) < 3 {
		for _, label := range labels {
			s.labels[label]++
		}
	}
	if repo != "" {
		s.repos[repo] = true
	}
	for _, agent := range agents {
		if agent != "" {
			s.agents[agent] = true
		}
	}
}

func (s IssueSuggestionSet) Values() IssueSuggestions {
	labels := slices.SortedFunc(maps.Keys(s.labels), func(a, b string) int {
		if order := cmp.Compare(s.labels[b], s.labels[a]); order != 0 {
			return order
		}
		return cmp.Compare(a, b)
	})
	return IssueSuggestions{
		Labels: append([]string{}, labels[:min(len(labels), 8)]...),
		Agents: append([]string{}, slices.Sorted(maps.Keys(s.agents))...),
		Repos:  append([]string{}, slices.Sorted(maps.Keys(s.repos))...),
	}
}

// uplinkDisplay interprets the host-agent naming convention only for owner
// fallbacks. A supplied host wins. Never use the result as a session key.
func uplinkDisplay(owner, host string) (string, string) {
	i := strings.LastIndexByte(owner, '-')
	if i <= 0 || host != "" && host != owner[:i] {
		return owner, host
	}
	switch agent := owner[i+1:]; agent {
	case "agy", "claude", "codex":
		if issueHostPattern.MatchString(owner[:i]) {
			return agent, owner[:i]
		}
	}
	return owner, host
}

// IssueRunLabel formats a run actor for issue suggestions and filtering.
func IssueRunLabel(actor string) string { return workerLabel(uplinkDisplay(actor, "")) }

func (lock *IssueLock) workerDisplay() (string, string) {
	if lock.Agent != "" && lock.Agent != lock.Owner {
		return lock.Agent, lock.Host
	}
	return uplinkDisplay(lock.Owner, lock.Host)
}

func IssueWorkerLabel(lock *IssueLock) string {
	return workerLabel(lock.workerDisplay())
}

func workerLabel(name, host string) string {
	if host != "" {
		return name + "@" + host
	}
	return name
}
