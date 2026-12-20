package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func renderHoldStats(out io.Writer, value map[string]any, detail bool) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var stats model.AssistStats
	if err = json.Unmarshal(raw, &stats); err != nil {
		return err
	}
	var text string
	text += fmt.Sprintf("Fix-resume stats: %s to %s\n", stats.Since.Format(time.RFC3339), stats.Until.Format(time.RFC3339))
	text += holdStatsSummary(stats, detail)
	text += "Steps continued after a resume count observed continuations, whether they later pass or fail; terminal resumes require a resumed-step container start. Successful continuations count those that passed. Minutes not repeated use the largest measured run-start-to-hold time per run; the final unassisted run is still required.\n"
	if stats.CoveredThrough != nil {
		text += "covered through " + stats.CoveredThrough.Format(time.RFC3339Nano) + "\n"
	} else {
		text += "covered through unknown\n"
	}
	if stats.RefusalsSince == nil {
		text += "refusal reasons recorded since unknown\n"
	} else {
		text += "refusal reasons recorded since " + stats.RefusalsSince.Format(time.RFC3339) + "\n"
	}
	text += "participants recorded since "
	if stats.ParticipantsSince == nil {
		text += "unknown"
	} else {
		text += stats.ParticipantsSince.Format(time.RFC3339)
	}
	if stats.ParticipantsPartial {
		text += "; participant figures partial"
	}
	text += "\n"
	text += "Earlier input refusal history: unknown; refusal timing covers loaded cohort audits.\n"
	if stats.Partial {
		text += "partial: " + safeDisplay(stats.PartialReason) + "\n"
		if stats.CoveredThrough == nil {
			text += "Coverage: no fully loaded runs.\n"
		} else {
			text += fmt.Sprintf("Coverage: newest matching runs through sequence %d inclusive; ordered by SQLite run-start milliseconds, then sequence descending.\n", stats.CoveredSequence)
		}
	}
	if stats.Claims != nil {
		text += fmt.Sprintf("Live claims: push %d; run %d; explicit %d\nClaims ended unrenewed, last 24h: %d\n", stats.Claims.LiveBySource["push"], stats.Claims.LiveBySource["run"], stats.Claims.LiveBySource["explicit"], stats.Claims.EndedUnrenewed24h)
	} else {
		text += "Live claims: unknown\n"
	}
	text += statsHistoryRows(stats, detail)
	if detail {
		text += holdStatsMethod(stats)
	}
	_, err = io.WriteString(out, text)
	return err
}

func holdStatsMethod(stats model.AssistStats) string {
	var text string
	for _, d := range stats.Definitions {
		text += fmt.Sprintf("%s (%s). %s\n", d.Metric, d.Unit, d.Meaning)
	}
	text += fmt.Sprintf("Per-run evidence cap: %d rows per kind.\n", stats.RowCap)
	text += "Execs and live resumes count audited dispatch intents; terminal resumes count accepted continuations.\n"
	text += "Holds offered count recorded openings and cycles, including holds never opened.\n"
	text += "Agent rows credit recorded claims, looks, execs and resumes by label.\n"
	text += "Unrecorded hold reasons describe saved evidence; missing records do not prove a refused offer.\n"
	text += "Action repeats within 60 s per hold, actor and reason count once; reported blocks count once per hold.\n"
	text += "Hold-to-resume measures recorded hold start to resume intent.\n"
	text += "Median run duration uses completed unassisted runs in this window; missing or inconsistent timestamps are excluded.\n"
	return text
}

func holdStatsRows(c model.AssistStatsCounts, detail bool) string {
	s := fmt.Sprintf("Runs in window: %d\nPlanted holds excluded: %d\n", c.WindowRunCount, c.PlantedHoldsExcluded)
	s += fmt.Sprintf("Loaded assisted runs: %d\nAssisted runs with a failed step: %d\nHolds offered: %d; %s median/run\nHolds not offered: %d\n", c.RunCount, c.AssistedFailedRuns, c.HoldsOffered, statsNumber(c.MedianHoldsOfferedPerRun), c.HoldsNotOffered)
	s += statsReasonRows("  %s: %d\n", c.NotOfferedReasons)
	s += fmt.Sprintf("Failed steps: %d\n", c.FailedSteps)
	s += fmt.Sprintf("Holds opened: %d (claim, look, exec or resume)\nHolds not opened: %d\nCancelled while held: %d\nSuperseded while held: %d (of cancelled)\n", c.HoldsOpened, c.HoldsNotOpened, c.CancelledWhileHeld, c.SupersededWhileHeld)
	s += fmt.Sprintf("Notice returned to an agent: %d\nNotice returned to nobody: %d\n", c.HoldsNotOpenedTold, c.HoldsNotOpenedUntold)
	s += fmt.Sprintf("Holds with an exec, patch or resume: %d\nHolds only opened: %d\n", c.HoldsWithExecPatchOrResume, c.HoldsOnlyOpened)
	s += fmt.Sprintf("Patch or resume sent: %d\nPasses with new patch: %d\nPasses with earlier patch: %d\nPasses without patch: %d\n", c.HoldsWithPatchOrResume, c.PassesWithNewPatch, c.PassesWithUnchangedPatch, c.PassesWithoutPatch)
	s += fmt.Sprintf("Holds resumed: %d (%d passed, %d failed)\n", c.HoldsResumed, c.HoldsPassed, c.HoldsFailed)
	for _, a := range c.Agents {
		s += fmt.Sprintf("  Agent %s: holds acted on %d, resumed %d, passed %d, repair tried %d, patch or resume sent %d\n", holdStatsAgent(a), a.Opened, a.Resumed, a.Passed, a.RepairTried, a.PatchOrResumeTried)
	}
	s += fmt.Sprintf("Minutes not repeated: %s (upper bound; each resumed run needs a clean run; %d measured runs; %d unknown)\n", statsMinutes(c.MinutesNotRepeated), c.MinutesNotRepeatedSamples, c.MinutesNotRepeatedUnknown)
	s += fmt.Sprintf("Hold claims: %d\nHolds ended past estimate: %d\n", c.HoldClaims, c.HoldsEndedOverExpected)
	s += statsReasonRows("  Not opened, %s: %d\n", c.NotOpenedReasons)
	s += fmt.Sprintf("Failed steps without a recorded hold (offer unknown): %d\n", c.FailedStepsWithoutRecordedHold)
	s += statsReasonRows("  %s: %d\n", c.UnrecordedHoldReasons)
	s += fmt.Sprintf("Exec sessions: %d; %s median/run\nResumes: %d; %s median/run\nResumed runs that passed: %d\nResumed runs that failed again: %d\nResumed runs with unknown outcome: %d\n", c.ExecSessions, statsNumber(c.MedianExecSessionsPerRun), c.Resumes, statsNumber(c.MedianResumesPerRun), c.ResumedPassedRuns, c.ResumedFailedRuns, c.ResumedUnknownRuns)
	s += fmt.Sprintf("Patches captured: %d\nReleased holds: %d\nExpired holds: %d\n", c.PatchesCaptured, c.ReleasedHolds, c.ExpiredHolds)
	s += statsReasonRows("  Expired, %s: %d\n", c.ExpiredHoldReasons)
	s += statsReasonRows("Outcome cause %s: %d\n", c.OutcomeCauses)
	if c.RefusalCount == 0 {
		s += "Action refusals (recorded): none\n"
	} else {
		s += fmt.Sprintf("Action refusals (recorded): %d\n", c.RefusalCount)
	}
	if detail {
		for _, step := range slices.Sorted(maps.Keys(c.ResumesByFromStep)) {
			s += fmt.Sprintf("Resume from %s: %d\n", safeDisplay(step), c.ResumesByFromStep[step])
		}
	}
	s += statsReasonRows("Refusal %s: %d\n", c.Refusals) + statsReasonRows("Release %s: %d\n", c.ReleaseReasons)
	s += fmt.Sprintf("Median hold to resume: %s (%d resumes; %d unknown)\n", statsDuration(c.HoldToResumeSeconds, time.Second), c.HoldToResumeSamples, c.HoldToResumeUnknown)
	s += fmt.Sprintf("Steps continued after a resume: %d\nSuccessful continuations: %d\nMedian run: %s (completed unassisted runs)\n", c.StepsContinued, c.SuccessfulContinuations, statsDuration(c.MedianRunMinutes, time.Minute))
	return s
}

func statsHistoryRows(stats model.AssistStats, detail bool) string {
	s := fmt.Sprintf("Red to green: %s (%d closed, %d open episodes)\n", statsDuration(stats.RedToGreen.All.MedianMinutes, time.Minute), stats.RedToGreen.All.Episodes, stats.RedToGreen.Open)
	for _, row := range []struct {
		name  string
		group model.RedToGreenGroup
	}{
		{"With a passing resume", stats.RedToGreen.WithResume},
		{"Without a passing resume", stats.RedToGreen.WithoutResume},
	} {
		s += fmt.Sprintf("  %s: %s (%d episodes)\n", row.name, statsDuration(row.group.MedianMinutes, time.Minute), row.group.Episodes)
	}
	s += "Rebuilds avoided: unknown\n"
	if detail || stats.RunID != "" {
		for _, run := range stats.RepairedRuns {
			next := "unknown"
			if run.NextCleanRunPassed != nil {
				next = fmt.Sprintf("%s (passed: %t)", statsLine(run.NextCleanRunID), *run.NextCleanRunPassed)
			}
			s += fmt.Sprintf("  %s | next clean run: %s\n", statsLine(run.RunID), next)
		}
	}
	return s
}

// statsReasonRows renders one detail row per reason count with a display-safe reason.
func statsReasonRows(format string, reasons []model.AssistReasonCount) string {
	s := ""
	for _, r := range reasons {
		s += fmt.Sprintf(format, safeDisplay(r.Reason), r.Count)
	}
	return s
}

func statsDuration(value *float64, unit time.Duration) string {
	if value == nil {
		return "unknown"
	}
	return (time.Duration(*value * float64(unit))).Truncate(time.Second).String()
}

func statsNumber(value *float64) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprintf("%g", *value)
}

func statsTopRows(title string, runs []model.AssistRunContribution) string {
	s := title + "\n"
	if len(runs) == 0 {
		return s + "none\n"
	}
	for _, r := range runs {
		s += fmt.Sprintf("%s | %s | %d (%.1f%%)\n", statsLine(r.ID), statsLine(r.Repo), r.Count, r.SharePercent)
	}
	return s
}

func holdStatsSummary(stats model.AssistStats, detail bool) string {
	text := "Totals"
	if stats.Repositories != nil {
		text += fmt.Sprintf(" across %d repositories", len(stats.Repositories))
	}
	if stats.Totals.SkewNote != "" {
		text += ": " + statsLine(stats.Totals.SkewNote)
	}
	text += "\n" + holdStatsRows(stats.Totals, detail)
	text += "Activity medians include every loaded assisted run, including zeros.\n"
	text += "Skew means one run exceeds 25% of execs, holds or resumes.\n"
	for _, repo := range stats.Repositories {
		text += fmt.Sprintf("Repository: %s | %d runs | execs %d (%s median/run) | holds %d (%s median/run) | resumes %d (%s median/run)\n", statsLine(repo.Repo), repo.RunCount, repo.ExecSessions, statsNumber(repo.MedianExecSessionsPerRun), repo.HoldsOffered, statsNumber(repo.MedianHoldsOfferedPerRun), repo.Resumes, statsNumber(repo.MedianResumesPerRun))
		text += holdStatsRows(repo.AssistStatsCounts, detail)
	}
	text += statsTopRows("Top exec runs (up to 5):", stats.Totals.TopExecRuns)
	text += statsTopRows("Top hold runs (up to 5):", stats.Totals.TopHoldRuns)
	return text
}

func statsLine(text string) string {
	return strings.ReplaceAll(safeDisplay(text), "\n", " ")
}

func statsMinutes(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.1f", *v)
}

// holdStatsAgent names the unverified label apart from the identity behind it.
func holdStatsAgent(a model.AssistAgentCount) string {
	if a.Agent == a.Actor {
		return safeDisplay(a.Agent)
	}
	return safeDisplay(a.Agent) + " of " + safeDisplay(a.Actor)
}
