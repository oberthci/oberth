package main

import (
	"encoding/json"
	"fmt"
	"io"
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
	text += holdStatsRows(stats.Totals, detail)
	text += "Time saved is an estimate.\n"
	if stats.CoveredThrough != nil {
		text += "covered through " + stats.CoveredThrough.Format(time.RFC3339Nano) + "\n"
	} else {
		text += "covered through unknown\n"
	}
	if stats.RefusalsSince == nil {
		text += "refusal reasons recorded since unknown\n"
	} else {
		text += "refusal reasons recorded since " + stats.RefusalsSince.Format(time.RFC3339Nano) + "\n"
	}
	text += "Earlier input refusal history: unknown; refusal timing covers loaded cohort audits.\n"
	if stats.Partial {
		text += fmt.Sprintf("partial: row cap %d reached; counts and estimates cover fully loaded runs only\n", stats.RowCap)
	}
	if detail {
		text += "Window: run start in [since, until); creation time for never-started runs.\n"
		text += "Execs and resumes count audited dispatch intents, including uncertain dispatch.\n"
		text += "Holds offered count recorded cycles; unrecorded offers are unknown.\n"
		text += "Unrecorded hold reasons describe saved evidence; missing records do not prove a refused offer.\n"
		text += "Repeats within 60 s per run, actor, reason and step count once.\n"
		text += "Pickup-to-resume measures recorded cycle opening to resume intent.\n"
		text += "Time saved: for each confirmed resume in a run that later passed, held failed attempt start minus run start.\n"
		text += "Cycles require passed or failed helper outcomes; other outcomes are unknown.\n"
		text += "Missing, replaced or inconsistent timestamps are unknown and excluded; median averages the middle pair.\n"
		for _, repo := range stats.Repositories {
			text += "\nRepository: " + safeDisplay(repo.Repo) + "\n" + holdStatsRows(repo.AssistStatsCounts, detail)
		}
	}
	_, err = io.WriteString(out, text)
	return err
}

func holdStatsRows(c model.AssistStatsCounts, detail bool) string {
	s := fmt.Sprintf("Assisted runs with a failed step: %d\nHolds offered: %d\nHolds not offered: %d\n", c.AssistedFailedRuns, c.HoldsOffered, c.HoldsNotOffered)
	if detail {
		for _, r := range c.NotOfferedReasons {
			s += fmt.Sprintf("  %s: %d\n", safeDisplay(r.Reason), r.Count)
		}
	}
	s += fmt.Sprintf("Failed steps without a recorded hold (offer unknown): %d\n", c.FailedStepsWithoutRecordedHold)
	if detail {
		for _, r := range c.UnrecordedHoldReasons {
			s += fmt.Sprintf("  %s: %d\n", safeDisplay(r.Reason), r.Count)
		}
	}
	s += fmt.Sprintf("Exec sessions: %d\nResumes: %d\nResumed runs that passed: %d\nResumed runs that failed again: %d\nResumed runs with unknown outcome: %d\n", c.ExecSessions, c.Resumes, c.ResumedPassedRuns, c.ResumedFailedRuns, c.ResumedUnknownRuns)
	s += fmt.Sprintf("Patches captured: %d\nReleased or abandoned holds: %d\nExpired holds: %d\n", c.PatchesCaptured, c.ReleasedHolds, c.ExpiredHolds)
	refusals := 0
	for _, r := range c.Refusals {
		refusals += r.Count
	}
	if refusals == 0 {
		s += "Arming/input refusals (recorded): none\n"
	} else {
		s += fmt.Sprintf("Arming/input refusals (recorded): %d\n", refusals)
	}
	if detail {
		for _, r := range c.Refusals {
			s += fmt.Sprintf("Refusal %s: %d\n", safeDisplay(r.Reason), r.Count)
		}
		for _, r := range c.AbandonReasons {
			s += fmt.Sprintf("Abandon %s: %d\n", safeDisplay(r.Reason), r.Count)
		}
	}
	s += fmt.Sprintf("Median pickup to resume: %s (%d resumes; %d unknown)\n", statsDuration(c.HoldToResumeSeconds), c.HoldToResumeSamples, c.HoldToResumeUnknown)
	s += fmt.Sprintf("Estimated time saved: %s total; %s median (%d resumes; %d unknown)\n", statsDuration(c.TimeSavedSeconds), statsDuration(c.MedianTimeSavedSeconds), c.TimeSavedResumes, c.TimeSavedUnknown)
	if detail {
		for _, r := range c.TimeSavedUnknownReasons {
			s += fmt.Sprintf("  %s: %d\n", safeDisplay(r.Reason), r.Count)
		}
	}
	return s
}

func statsDuration(seconds *float64) string {
	if seconds == nil {
		return "unknown"
	}
	return (time.Duration(*seconds * float64(time.Second))).Round(time.Millisecond).String()
}
