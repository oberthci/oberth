package apicontract

// EventsTools declares the events service operations.
type EventsTools struct {
	EventsWait      Binding[EventsWaitArgs, EventResult]    `tool:"events_wait" access:"push" summary:"Wait for matching durable events or recover after a gap." desc:":push requires own:true and CI kinds. Keep next_after_id and filters; after a gap use after_id and read state." wait:"true" cursors:"true"`
	ScheduleList    Binding[ScheduleListArgs, SchedulePage] `tool:"schedule_list" summary:"Read authored schedules and their visible admission state." desc:"Read authored schedules and their admission state; pick the exact entry before pausing, resuming or triggering." get:"/api/schedules"`
	SchedulePause   Binding[SchedulePauseArgs, Receipt]     `tool:"schedule_pause" summary:"Pause future admission for an authored schedule entry." desc:"Pause future admission for an authored schedule entry; verify with schedule_list." access:"repository_admin" mutation:"true" check:"schedule_list"`
	ScheduleResume  Binding[ScheduleResumeArgs, Receipt]    `tool:"schedule_resume" summary:"Resume future admission for a paused schedule entry." desc:"Resume future admission for a paused schedule entry; schedule_list shows its next occurrence." access:"repository_admin" mutation:"true" check:"schedule_list"`
	ScheduleTrigger Binding[ScheduleTriggerArgs, Receipt]   `tool:"schedule_trigger" summary:"Start an immediate occurrence of an authored schedule." desc:"Request an immediate occurrence of an authored schedule entry; find the accepted run with run_list." access:"repository_admin" mutation:"true" check:"schedule_list"`
	SyncStatus      Binding[SyncStatusArgs, SyncStatus]     `tool:"sync_status" command:"lock status" summary:"Show native lock holders and waiters." desc:"Inspect current native lock holders and waiters in scope. Use the affected run state to decide the next observation."`
	SystemStatus    Binding[SystemStatusArgs, SystemStatus] `tool:"system_status" summary:"Show installation health and readiness." desc:"Read authorized system health and readiness facts. Repeated not ready results never authorize an upgrade, rollback or restart. Inspect the reported component and remedy; keep observing runs in flight. Maintenance needs explicit authorization for its target and changes after reviewing active runs." get:"/api/status"`
}
