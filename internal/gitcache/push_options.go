package gitcache

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/workflowpolicy"
	"strings"
)

type PushOptions struct {
	Agent  string
	Host   string
	Assist *bool
	Run    bool
	Resume bool
	File   string
}

func ParsePushOptions(options []string) (PushOptions, error) {
	var result PushOptions
	seen := make(map[string]bool)
	for _, option := range options {
		k, v, ok := strings.Cut(option, "=")
		if !ok || seen[k] {
			return result, refuseOptions()
		}
		seen[k] = true
		if err := result.parseOption(k, v); err != nil {
			return result, err
		}
	}
	if result.Resume {
		if seen["oberth.run"] && !result.Run {
			return result, refuseOptions()
		}
		result.Run = true
	}
	if result.File != "" && !result.Run {
		return result, refuseOptions()
	}
	return result, nil
}
func (result *PushOptions) parseOption(k, v string) error {
	if k == "oberth.agent" || k == "oberth.host" {
		return result.parseSessionOption(k, v)
	}
	if k == "oberth.file" {
		if workflowpolicy.ValidateFile(v) != nil {
			return refuseOptions()
		}
		result.File = v
		return nil
	}
	if v != "0" && v != "1" {
		return refuseOptions()
	}
	switch k {
	case "oberth.assist":
		result.Assist = new(v == "1")
	case "oberth.run":
		result.Run = v == "1"
	case "oberth.resume":
		result.Resume = v == "1"
	default:
		return refuseOptions()
	}
	return nil
}

func (result *PushOptions) parseSessionOption(k, v string) error {
	session := model.IssueSession{Agent: result.Agent, Host: result.Host}
	if k == "oberth.agent" {
		session.Agent = v
	} else {
		session.Host = v
	}
	if v == "" || !session.Valid() {
		return refuseOptions()
	}
	result.Agent, result.Host = session.Agent, session.Host
	return nil
}

func refuseOptions() error { return &OptionsError{} }

type OptionsError struct{}

func (*OptionsError) Error() string {
	return reasonOptions + ". " + remedyOptions
}
