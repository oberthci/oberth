package main

import (
	"strconv"
	"testing"
)

func TestNodeTuningCLICombinesSizingClassesAndParallel(t *testing.T) {
	for _, command := range []string{"install", "upgrade"} {
		flags := installationFlags(command)
		if err := flags.Parse([]string{"--parallel", "12", "--run-sizing", `{"allocatableMilliCPU":10500,"nonRunMilliCPU":1100,"typicalPodMilliCPU":[2000,500,500]}`, "--run-priorities", `{"release":30000,"lint":0}`}); err != nil {
			t.Fatal(err)
		}
		r := installationRequest{name: command, flags: flags}
		s := installationSession{request: r, choices: r.choices()}
		if err := s.nativeChoices(); err != nil {
			t.Fatal(err)
		}
		runs := s.choices.Values["runs"].(map[string]any)
		if runs["sizing"] == nil || runs["priorityClasses"] == nil || s.choices.Parallel == nil || *s.choices.Parallel != 12 {
			t.Fatal(command, s.choices)
		}
	}
}

func TestNativeParallelOverrideAndAutomaticFlags(t *testing.T) {
	for _, command := range []string{"install", "upgrade"} {
		for _, value := range []string{"auto", "0", "8"} {
			flags := installationFlags(command)
			if err := flags.Parse([]string{"--parallel", value}); err != nil {
				t.Fatal(err)
			}
			choices := (installationRequest{name: command, flags: flags}).choices()
			if value == "auto" {
				runs, ok := choices.Values["runs"].(map[string]any)
				if !ok || runs["parallel"] != nil || choices.Parallel != nil {
					t.Fatal(choices)
				}
			} else if choices.Parallel == nil || strconv.Itoa(*choices.Parallel) != value {
				t.Fatal(choices)
			}
		}
		if err := installationFlags(command).Parse([]string{"--parallel", "garbage"}); err == nil {
			t.Fatal("invalid parallel value passed flag parsing", command)
		}
	}
}
