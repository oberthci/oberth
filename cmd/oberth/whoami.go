package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
)

// whoami reports saved metadata without loading certificates or credentials.
func whoami(s *flowSession, args []string) error {
	f := flowFlags("whoami")
	if _, err := parseFlow(f, args); err != nil {
		return err
	}
	if s.options.transport != (client.Options{}) {
		return usageProblems{"whoami reads a local profile; use --profile instead of transport overrides."}
	}
	name := *flagValue[string](f, "profile")
	if name == "" {
		name = s.app.env("OBERTH_PROFILE")
	}
	profile, dir, err := client.SelectedPublicProfile(s.app.base, name)
	if err != nil {
		return flowError("whoami_metadata", nil)
	}
	if dir == "" {
		return flowError("whoami_profile", nil)
	}
	if !validWhoamiProfile(profile, dir) {
		return flowError("whoami_metadata", nil)
	}
	repository, err := s.git("config", "--get", "oberth.repository")
	if err != nil {
		repository = ""
	}
	if repository != "" && !validWhoamiName(repository) {
		return flowError("whoami_metadata", nil)
	}
	result := localIdentity{
		Profile: filepath.Base(dir), ServerURL: profile.ServerURL,
		Identity: profile.Identity, Scope: profile.Scope, Repository: repository,
	}
	s.last, _ = json.Marshal(result)
	return s.fact("profile: %s\nserver: %s\nidentity: %s\nsaved scope: %s\nrepository: %s", result.Profile, result.ServerURL, result.Identity, strings.Join(result.Scope, ", "), result.Repository)
}

func validWhoamiProfile(profile client.Profile, dir string) bool {
	server, err := apicontract.ParseServerAddress(profile.ServerURL)
	if err != nil || server.Scheme != "https" || !validWhoamiName(filepath.Base(dir)) || profile.Identity != "" && !validWhoamiName(profile.Identity) {
		return false
	}
	for _, scope := range profile.Scope {
		if !validWhoamiName(scope) {
			return false
		}
	}
	return true
}

func validWhoamiName(name string) bool {
	return name != "" && len(name) <= 256 && strings.TrimSpace(name) == name && !strings.ContainsFunc(name, unicode.IsControl)
}

type localIdentity struct {
	Profile    string   `json:"profile"`
	ServerURL  string   `json:"server_url"`
	Identity   string   `json:"identity"`
	Scope      []string `json:"scope"`
	Repository string   `json:"repository"`
}
