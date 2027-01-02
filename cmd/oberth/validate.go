package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/app"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/reponame"
	"github.com/oberthci/oberth/internal/schedule"
	"github.com/oberthci/oberth/internal/workflowpolicy"
	"github.com/oberthci/oberth/pkg/argoworkflow"
)

type validationResult struct {
	OK        bool                        `json:"ok"`
	File      string                      `json:"file"`
	Plan      *admissioncontract.Plan     `json:"plan,omitempty"`
	Refusals  []admissioncontract.Finding `json:"refusals"`
	Needs     []admissioncontract.Finding `json:"needs"`
	Findings  []admissioncontract.Finding `json:"findings,omitempty"`
	Effective []wf.Template               `json:"effective,omitempty"`
	Detail    string                      `json:"detail,omitempty"`
}

func (s *flowSession) validateDocument(path string, document []byte, flags *flag.FlagSet) error {
	selected := validationSelectedFile(path)
	effective := *flagValue[bool](flags, "effective")
	if selected == schedule.FileName {
		if effective || flagProvided(flags, "schedule") {
			return usageProblems{"Use --effective and --schedule with a workflow file."}
		}
		return s.validateScheduleFile(path, document)
	}
	_, release, err := workflowpolicy.Select(nil, workflowpolicy.SelectionRequest{File: selected})
	if err != nil {
		return err
	}
	r := admissioncontract.PrepareRequest{Mode: admissioncontract.ModeInspect, SelectedFile: selected, Document: document, Trigger: model.TriggerBranch}
	r.Repository = s.validationRepository()
	if flagProvided(flags, "schedule") {
		r.ScheduleEntry = *flagValue[string](flags, "schedule")
		if release || !schedule.ValidName(r.ScheduleEntry) {
			return usageProblems{"Use --schedule <entry> with a CI file and a valid entry name."}
		}
		r.Trigger = model.TriggerSchedule
		r.ScheduleFileSet = selected != workflowpolicy.BuildFile
	} else if release {
		r.Trigger = model.TriggerTag
	}
	result := newValidationResult(path)
	if r.Trigger == model.TriggerSchedule {
		result.Needs = append(result.Needs, admissioncontract.Finding{
			Path: "schedules[" + r.ScheduleEntry + "].notify", Code: "live", Installation: true,
			Reason: "schedule notify is unverified",
			Remedy: "Validate .oberth/schedule.yaml, then check the schedule on the server for notify bindings.",
		})
	}
	err = s.inspectWorkflow(&result, r, release, effective)
	return s.finishValidation(result, err)
}

func newValidationResult(path string) validationResult {
	return validationResult{File: path, Refusals: []admissioncontract.Finding{}, Needs: []admissioncontract.Finding{}}
}

func (s *flowSession) inspectWorkflow(result *validationResult, r admissioncontract.PrepareRequest, release, effective bool) error {
	hooks := admissioncontract.PrepareHooks{OfflineValidation: true}
	if effective {
		hooks.InspectTemplate = func(t wf.Template) {
			result.Effective = append(result.Effective, t)
		}
	}
	if !release {
		hooks.HoldTTL, hooks.HoldNoticeTTL = admissioncontract.DefaultHoldTTL, admissioncontract.DefaultHoldNoticeTTL
	}
	prepared, err := argoworkflow.Prepare(s.ctx, r, argoworkflow.Policy{Release: release}, hooks)
	if err != nil {
		var refused *argoworkflow.AdmissionError
		if !errors.As(err, &refused) {
			return err
		}
		result.Refusals = refused.Findings
		result.Needs = append(result.Needs, refused.Needs...)
		result.Detail = refused.Detail
		if !s.options.json && slices.ContainsFunc(refused.Findings, func(f admissioncontract.Finding) bool { return f.Code == "native" }) {
			s.options.detail = true
		}
		return err
	}
	view := prepared.View()
	for _, f := range view.Findings {
		if f.Advisory {
			result.Findings = append(result.Findings, f)
		} else {
			result.Needs = append(result.Needs, f)
		}
	}
	if r.Trigger == model.TriggerSchedule {
		if err := result.validateScheduleSpec(view.Workflow.Spec); err != nil {
			return err
		}
	}
	result.Plan = &view.Plan
	return nil
}

func (result *validationResult) validateScheduleSpec(spec wf.WorkflowSpec) error {
	err := app.ValidateScheduleExpressions(spec)
	var refused *app.Refusal
	if errors.As(err, &refused) {
		result.Refusals = refused.Problems
		result.Detail = errorRefusal(err).Detail
		result.Effective = nil
	}
	return err
}

func (s *flowSession) finishValidation(result validationResult, err error) error {
	result.OK = err == nil
	if outputErr := s.validationOutput(result); outputErr != nil {
		return outputErr
	}
	return err
}

func (s *flowSession) validateScheduleFile(path string, document []byte) error {
	result := newValidationResult(path)
	file, err := schedule.Parse(document, schedule.Limits{}, s.app.config.Time())
	if err != nil {
		file.Refused = []schedule.Refusal{{Error: err}}
	}
	result.Needs = append(result.Needs, admissioncontract.Finding{
		Path: "schedules[].file/notify", Code: "live", Installation: true,
		Reason: "schedule admission is unverified",
		Remedy: "Check schedules on the server to verify workflow files, notify outputs, accounts and grants.",
	})
	var details []string
	for _, r := range file.Refused {
		problem := errorRefusal(r.Error)
		where := "schedules"
		if r.Name != "" {
			where += "[" + r.Name + "]"
		}
		result.Refusals = append(result.Refusals, admissioncontract.Finding{
			Path: where, Code: "schedule", Reason: problem.Reason, Remedy: problem.Remedy,
		})
		details = append(details, problem.Detail)
	}
	if len(details) > 0 {
		result.Detail = strings.Join(details, "\n")
		err = file.Refused[0].Error
		if len(details) > 1 {
			problem := publicerr.New(publicerr.InvalidInput, "Several schedules are invalid", result.Refusals[0].Remedy, nil)
			problem.Detail = result.Detail
			err = problem
		}
		if !s.options.json {
			s.options.detail = true
		}
	}
	return s.finishValidation(result, err)
}

func (s *flowSession) validationRepository() string {
	if repository, _ := s.git("config", "--local", "--get", "oberth.repository"); repository != "" {
		if _, err := reponame.ParseRepository(repository); err == nil {
			return repository
		}
	}
	return ""
}

// Local checkout prefixes are not part of a run's selected repository file.
func validationSelectedFile(path string) string {
	selected := filepath.ToSlash(filepath.Clean(path))
	if at := strings.LastIndex(selected, "/.oberth/"); at >= 0 {
		selected = selected[at+1:]
	}
	if workflowpolicy.ValidateFile(selected) != nil {
		return "workflow.yaml"
	}
	return selected
}

func (s *flowSession) validationOutput(result validationResult) error {
	if s.options.json {
		return json.NewEncoder(s.app.out).Encode(result)
	}
	if err := s.validationFindings(s.app.diagnostic, result.File, result.Refusals); err != nil {
		return err
	}
	if err := s.validationPlan(result); err != nil {
		return err
	}
	if len(result.Needs) > 0 {
		if err := s.fact("Not checked offline:"); err != nil {
			return err
		}
	}
	if err := s.validationFindings(s.app.out, result.File, result.Needs); err != nil {
		return err
	}
	if err := s.validationFindings(s.app.out, result.File, result.Findings); err != nil {
		return err
	}
	if result.OK {
		return s.fact("%s valid offline", result.File)
	}
	return nil
}

func (s *flowSession) validationPlan(result validationResult) error {
	if len(result.Effective) != 0 {
		encoder := json.NewEncoder(s.app.out)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result.Effective); err != nil {
			return err
		}
	}
	if result.Plan != nil {
		for _, entry := range result.Plan.Entries {
			if err := s.fact("%s", entry.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *flowSession) validationFindings(out io.Writer, file string, findings []admissioncontract.Finding) error {
	for _, f := range findings {
		if err := s.validationFinding(out, file, f); err != nil {
			return err
		}
	}
	return nil
}

func (s *flowSession) validationFinding(out io.Writer, file string, f admissioncontract.Finding) error {
	if err := writeWrapped(out, safeDisplay(fmt.Sprintf("%s %s: %s; %s", file, f.Path, f.Reason, f.Remedy))); err != nil {
		return err
	}
	if f.Command != "" {
		_, err := fmt.Fprintln(out, "  "+safeDisplay(f.Command))
		return err
	}
	return nil
}
