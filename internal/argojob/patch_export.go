package argojob

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const secretCaptureReason = "patch captures secret-bearing source"

// The sealed admission already includes native secret env/volume routes and
// declared artifact taint and selected grants. Only this contributor's facts apply.
func patchStepHasSecrets(r stateport.Run, step string) bool {
	for _, entry := range r.Admission.Plan.Entries {
		if entry.Path != step {
			continue
		}
		// Admission's selected-grant and native-input facts survive persistence;
		// the private Template key and display Name are not grant selectors.
		return entry.SecretRoute || entry.CredentialIntent
	}
	return true // Missing provenance cannot authorize captured workspace bytes.
}

// This concerns export only. Optional checking and export snapshots can never
// reject a repair or its source checkpoint.
type patchExportCapture struct {
	run     stateport.Run
	request HoldResumeRequest
	before  assistpatch.State
	capture assistpatch.Capture
}

func (e *Executor) recordPatchExport(ctx context.Context, next *assistpatch.State, input patchExportCapture) {
	r, q, before, capture := input.run, input.request, input.before, input.capture
	next.ExportParts = maps.Clone(before.ExportParts)
	if next.ExportParts == nil {
		next.ExportParts = map[string]assistpatch.ExportPart{}
	}
	if len(before.ExportParts) == 0 && len(before.Overlay) > 0 {
		next.ExportParts[""] = assistpatch.ExportPart{Reason: "earlier patch origin unavailable"}
	}
	if len(capture.Changes) == 0 {
		preserveExportDigest(before, next)
		return
	}
	if _, known := next.ExportParts[q.Hold.Step]; !known && len(next.ExportParts) >= assistpatch.MaxFiles {
		next.ExportParts[""] = assistpatch.ExportPart{Reason: "patch export exceeds part bounds"}
		next.CheckedDigest = ""
		return
	}
	part := patchContribution(before, *next, capture, next.ExportParts[q.Hold.Step])
	if e.unsafePatchCapture(ctx, input) {
		part.Reason = secretCaptureReason
	}
	if opaquePatchPreimage(before, next.ExportParts, q.Hold.Step, capture) {
		part.Reason = secretCaptureReason
	}
	next.ExportParts[q.Hold.Step] = part
	if !exportPartsBounded(next.ExportParts) {
		part.Files = nil
		part.Reason = "patch export exceeds part bounds"
	}
	part = e.checkExportPart(ctx, r, *next, part)
	next.ExportParts[q.Hold.Step] = part
	e.checkCombinedExport(ctx, r, q.Hold.Step, next)
}

func (e *Executor) unsafePatchCapture(ctx context.Context, input patchExportCapture) bool {
	return (patchStepHasSecrets(input.run, input.request.Hold.Step) || patchOnlyStep(input.run, input.request.Hold.Step)) && !e.onlySubmittedPatch(ctx, input)
}

func preserveExportDigest(before assistpatch.State, next *assistpatch.State) {
	if before.Metadata.Digest == next.Metadata.Digest {
		next.CheckedDigest = before.CheckedDigest
	}
}

func patchContribution(before, next assistpatch.State, capture assistpatch.Capture, part assistpatch.ExportPart) assistpatch.ExportPart {
	if unknownPatchOrigin(part) {
		return part
	}
	priorReason := part.Reason
	part.Files = maps.Clone(part.Files)
	if part.Files == nil {
		part.Files = map[string]assistpatch.File{}
	}
	for path := range capture.Changes {
		file, ok := next.Overlay[path]
		if !ok {
			if _, changed := before.Overlay[path]; !changed {
				continue
			}
			file, ok = before.Base[path]
			if !ok {
				file = assistpatch.File{Deleted: true}
			}
		}
		part.Files[path] = file
	}
	part.Reason = ""
	if priorReason == "" {
		return part
	}
	if len(part.Files) == 0 {
		part.Reason = priorReason
	}
	for path := range part.Files {
		if _, replaced := capture.Changes[path]; !replaced {
			part.Reason = priorReason
		}
	}
	return part
}

func unknownPatchOrigin(part assistpatch.ExportPart) bool {
	return part.Reason != "" && len(part.Files) == 0
}

// A blocked predecessor cannot donate bytes or diff context through a later edit.
func opaquePatchPreimage(before assistpatch.State, parts map[string]assistpatch.ExportPart, step string, capture assistpatch.Capture) bool {
	for owner, prior := range parts {
		// Eviction removes payload bytes, never the restriction. Without the paths,
		// every subsequent edit may inherit that contribution, including its owner.
		if unknownPatchOrigin(prior) {
			return true
		}
		if owner == step || prior.Reason == "" {
			continue
		}
		for path := range capture.Changes {
			if _, ok := prior.Files[path]; ok {
				return true
			}
			if owner == "" {
				if _, ok := before.Overlay[path]; ok {
					return true
				}
			}
		}
	}
	return false
}

func (e *Executor) checkExportPart(ctx context.Context, r stateport.Run, s assistpatch.State, part assistpatch.ExportPart) assistpatch.ExportPart {
	if part.Reason != "" {
		return part
	}
	candidate, err := e.patchPartState(ctx, r, s, part)
	if err != nil {
		part.Reason = "patch export source unavailable"
		return part
	}
	if e.config.PatchSecrets != nil {
		err = e.checkPatchSecrets(ctx, r, &candidate)
	}
	if err != nil {
		part.Reason = publicerr.Classify(err).Reason()
	} else {
		part.CheckedDigest = candidate.Metadata.Digest
	}
	return part
}

func (e *Executor) checkCombinedExport(ctx context.Context, r stateport.Run, step string, s *assistpatch.State) {
	s.CheckedDigest = ""
	if patchExportNote(*s, r.StepNames()) != "" {
		return
	}
	if e.config.PatchSecrets != nil {
		if err := e.checkPatchSecrets(ctx, r, s); err != nil {
			part := s.ExportParts[step]
			part.Reason = publicerr.Classify(err).Reason()
			s.ExportParts[step] = part
			return
		}
	}
	s.CheckedDigest = s.Metadata.Digest
}

func (e *Executor) onlySubmittedPatch(ctx context.Context, input patchExportCapture) bool {
	r, q, before, capture := input.run, input.request, input.before, input.capture
	if !patchOnlyStep(r, q.Hold.Step) {
		return false
	}
	// The authenticated patch-only helper returns its server-submitted candidate,
	// never a workspace scan. This also covers a retry omitting the same submission.
	if q.Patch == "" {
		return true
	}
	submitted, err := e.captureSubmission(ctx, q, r, before)
	return err == nil && sameCaptureChanges(submitted, capture)
}

// Optional per-step snapshots share a 7 MiB / 256-file budget. Dropping only the
// new export snapshot preserves source recovery and the other exportable parts.
func exportPartsBounded(parts map[string]assistpatch.ExportPart) bool {
	bytes, files := 0, 0
	for _, part := range parts {
		for _, file := range part.Files {
			bytes += len(file.Data)
			files++
		}
	}
	return bytes <= assistpatch.MaxBytes && files <= assistpatch.MaxFiles && len(parts) <= assistpatch.MaxFiles
}

func (e *Executor) patchPartState(ctx context.Context, r stateport.Run, s assistpatch.State, part assistpatch.ExportPart) (assistpatch.State, error) {
	b, _ := mainBinding(r)
	base, err := e.patchBase(ctx, b, patchPaths(part.Files))
	if err != nil {
		return assistpatch.State{}, err
	}
	format := assistpatch.PatchFormatUnified
	if s.PatchFormat == assistpatch.PatchFormatUnifiedSHA256 {
		format = s.PatchFormat
	}
	patch, err := assistpatch.DiffForFormat(base.Files, part.Files, format)
	if err != nil {
		return assistpatch.State{}, err
	}
	s.Base, s.Overlay = base.Files, part.Files
	s.Patch = patch
	s.Metadata = model.AssistPatch{State: "sealed", Version: s.Metadata.Version, Digest: sourcecontract.Digest(patch), Size: int64(len(patch)), Files: assistpatch.Paths(part.Files)}
	return s, nil
}

func (e *Executor) exportPatchPart(ctx context.Context, r stateport.Run, s assistpatch.State, step string) (assistpatch.State, error) {
	if step == "" {
		if note := patchExportNote(s, r.StepNames()); note != "" {
			return assistpatch.State{}, patchExportRefusal(note, s.ExportParts)
		}
		if s.CheckedDigest != s.Metadata.Digest {
			return assistpatch.State{}, assistpatch.Unavailable()
		}
		return s, nil
	}
	part, ok := s.ExportParts[r.StepNames().StepPath(step)]
	if !ok {
		const reason = "step has no patch contribution"
		if r.Status != stepmodel.RunRunning {
			return assistpatch.State{}, assistpatch.Refuse(reason)
		}
		return assistpatch.State{}, patchHoldListRefusal(r.ID, reason, "Review contributing held steps by name, then read the combined patch at the last hold.")
	}
	if part.Reason != "" {
		return assistpatch.State{}, patchExportRefusal(fmt.Sprintf("Step %q: %s.", step, part.Reason), s.ExportParts)
	}
	candidate, err := e.patchPartState(ctx, r, s, part)
	if err != nil {
		return assistpatch.State{}, err
	}
	if part.CheckedDigest == "" || part.CheckedDigest != candidate.Metadata.Digest {
		return assistpatch.State{}, assistpatch.Unavailable()
	}
	return candidate, nil
}

func patchExportNote(s assistpatch.State, names admissioncontract.Plan) string {
	var blocked []string
	for step, part := range s.ExportParts {
		if part.Reason != "" {
			blocked = append(blocked, fmt.Sprintf("Step %q: %s.", names.StepSelector(step), part.Reason))
		}
	}
	slices.Sort(blocked)
	return strings.Join(blocked, " ")
}

func patchExportRefusal(note string, parts map[string]assistpatch.ExportPart) error {
	remedy := "Push your reviewed patch for a fresh run."
	for _, part := range parts {
		if part.Reason == "" && len(part.Files) > 0 && part.CheckedDigest != "" {
			remedy = "Read other parts with oberth run patch <run> --step <step>."
			break
		}
	}
	e := publicerr.New(publicerr.InvalidTransition, "patch export unavailable", remedy, nil)
	e.ID, e.Detail = "assist_patch", note
	return e
}
