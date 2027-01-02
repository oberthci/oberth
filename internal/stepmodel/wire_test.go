package stepmodel

import (
	"reflect"
	"strings"
	"testing"
)

// TestWireTags pins the fields and exact tags in docs/plans/README.md.
func TestWireTags(t *testing.T) {
	cases := []struct {
		value  any
		fields string
	}{
		{StepAttempt{}, "NodeID:node_id PodName:pod_name Status:status Attempt:attempt,omitempty"},
		{LogicalStepCounts{}, "Total:step_count Exact:steps_planned_exact Pending:pending Queued:queued Running:running Passed:passed Failed:failed Skipped:skipped Unknown:unknown"},
		{RetryHint{}, "Action:action ReasonCode:reason_code Detail:detail,omitempty After:after,omitempty"},
		{FailureRecord{}, "Class:failure_class Step:failed_step Name:failed_step_name NodeID:node_id Retry:retry_hint"},
		{LogSelector{}, "NodeID:node_id PodName:pod_name Container:container"},
		{AssistPatch{}, "PatchDigest:patch_digest Bytes:bytes Version:version State:state"},
		{RunStep{}, "ScheduleOutcome:schedule_outcome,omitempty Path:plan_path Name:name ParallelGroup:parallel_group,omitempty RerunFrom:rerun_from,omitempty CredentialIntent:credential_intent HoldAvailabilityUnknown:- AssistCount:assist_count,omitempty AssistState:assist_state,omitempty AssistDetail:assist_detail,omitempty Status:status HoldReason:hold_reason,omitempty DisplayReason:display_reason FailureClass:failure_class,omitempty Detail:detail,omitempty Timing:native_timing,omitempty Diagnostic:native_diagnostic,omitempty StartedAt:started_at FinishedAt:finished_at AttemptCount:attempt_count Attempts:attempts,omitzero Logs:logs,omitzero Report:report,omitempty"},
		{StepReport{}, "Parameter:parameter Value:value Reason:reason,omitempty"},
		{Review{}, "Repo:repo SHA:sha RunID:run_id Reviewer:reviewer Verdict:verdict Text:text IssueID:issue_id,omitempty RecordedAt:recorded_at"},
		{ReviewPage{}, "Reviews:reviews,omitempty MoreReviews:more_reviews,omitempty"},
		{RunSummary{}, "ReviewPage: ScheduleSkipped:schedule_skipped,omitempty ID:id Repo:repo Ref:ref ObjectSHA:object_sha CommitSHA:commit_sha Status:status DisplayReason:display_reason Detail:detail,omitempty Next:next,omitempty Timing:native_timing,omitempty Diagnostic:native_diagnostic,omitempty NativePhase:native_phase,omitempty CreatedAt:created_at StartedAt:started_at FinishedAt:finished_at LogicalStepCounts: Steps:steps,omitzero NextStepOffset:next_step_offset,omitempty Failure:failure,omitempty AssistCount:assist_count AssistDetail:assist_detail,omitempty AssistSteps:assist_steps,omitzero AssistPatch:assist_patch,omitempty PassedBeforePatch:passed_before_patch,omitempty"},
	}
	for _, tc := range cases {
		typ := reflect.TypeOf(tc.value)
		t.Run(typ.Name(), func(t *testing.T) {
			expected := strings.Fields(tc.fields)
			if typ.NumField() != len(expected) {
				t.Fatalf("field count = %d, want %d", typ.NumField(), len(expected))
			}
			for i, entry := range expected {
				name, tag, _ := strings.Cut(entry, ":")
				field := typ.Field(i)
				if field.Name != name || field.Tag.Get("json") != tag {
					t.Errorf("field %d = %s json:%q, want %s json:%q", i, field.Name, field.Tag.Get("json"), name, tag)
				}
			}
		})
	}
}
