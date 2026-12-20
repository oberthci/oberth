package model

import (
	"cmp"
	"maps"
	"slices"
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

func IssueWorkerLabel(lock *IssueLock) string {
	name := lock.Session().AgentLabel()
	if lock.Host != "" {
		return name + "@" + lock.Host
	}
	return name
}
