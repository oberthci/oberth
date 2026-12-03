package main

import (
	"flag"
	"time"
)

func addAssistFlags(f *flag.FlagSet) {
	f.String("assist-default", "", "Default assistance on eligible branch runs: on or off.")
	f.String("assist-ttl", "", "Assistance hold window, in whole seconds, at most 4h (for example 20m).")
	f.String("assist-default-ttl", "", "Default assistance hold duration, at least 1m and at most --assist-ttl.")
}

func (s *installationSession) assistChoices() error {
	assist := map[string]any{}
	var invalid error
	s.request.flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "assist-default":
			switch f.Value.String() {
			case "on", "off":
				assist["default_on"] = f.Value.String() == "on"
			default:
				invalid = installationProblem("Assistance default is invalid.", "Use --assist-default on or --assist-default off.")
			}
		case "assist-ttl", "assist-default-ttl":
			duration, err := time.ParseDuration(f.Value.String())
			if err != nil || duration%time.Second != 0 {
				invalid = installationProblem("Assistance duration is invalid.", "Use --"+f.Name+" with a duration in whole seconds, such as 3m.")
				return
			}
			key := "ttl_seconds"
			if f.Name == "assist-default-ttl" {
				key = "default_ttl_seconds"
			}
			assist[key] = int64(duration / time.Second)
		}
	})
	if invalid != nil {
		return invalid
	}
	if len(assist) > 0 {
		if s.choices.Values == nil {
			s.choices.Values = map[string]any{}
		}
		addNativeInputs(s.choices.Values, map[string]any{"assist": assist})
	}
	return nil
}
