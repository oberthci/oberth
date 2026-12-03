package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/oberthci/oberth/internal/installer"
)

func reviewCapacity(r installationRequest, in io.Reader, out io.Writer) error {
	if r.enabled("print-host-profile") {
		_, err := io.WriteString(out, installer.HostProfile())
		return err
	}
	input := &io.LimitedReader{R: in, N: 16<<20 + 1}
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	var evidence installer.CapacityEvidence
	if err := decoder.Decode(&evidence); err != nil || decoder.Decode(new(any)) != io.EOF || input.N <= 0 {
		return installationProblem("Capacity evidence is invalid.", "Provide one frozen capacity evidence JSON object on standard input, at most 16 MiB.")
	}
	advice := installer.AdviseCapacity(evidence)
	if r.text("output") == "json" {
		return json.NewEncoder(out).Encode(struct {
			Advice  installer.CapacityAdvice `json:"advice"`
			Host    []string                 `json:"host"`
			Runtime []string                 `json:"runtime"`
		}{advice, installer.ReviewHost(evidence.Host), installer.ReviewContainerdGC(evidence.ContainerdGC)})
	}
	lines := append(installer.CapacityLines(advice), installer.ReviewHost(evidence.Host)...)
	lines = append(lines, installer.ReviewContainerdGC(evidence.ContainerdGC)...)
	for _, line := range lines {
		if _, err := fmt.Fprintln(out, safeDisplay(line)); err != nil {
			return err
		}
	}
	return nil
}

func (s *installationSession) nativeChoices() error {
	if err := s.assistChoices(); err != nil {
		return err
	}
	for _, choice := range []struct {
		name   string
		decode func(string) (map[string]any, error)
	}{{"resources", installer.ResourceChoices}, {"run-policy", installer.RunPolicyChoices}, {"run-priorities", installer.RunPriorityChoices}, {"run-sizing", installer.RunSizingChoices}} {
		if s.request.text(choice.name) == "" {
			continue
		}
		values, err := choice.decode(s.request.text(choice.name))
		if err != nil {
			return err
		}
		if s.choices.Values == nil {
			s.choices.Values = map[string]any{}
		}
		addNativeInputs(s.choices.Values, values)
	}
	return nil
}

func addNativeInputs(choices, added map[string]any) {
	for name, value := range added {
		next, nested := value.(map[string]any)
		old, exists := choices[name].(map[string]any)
		if nested && exists {
			for key, item := range next {
				old[key] = item
			}
		} else {
			choices[name] = value
		}
	}
}
