package apicontract

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// IssuesTools declares the issues service operations.
type IssuesTools struct {
	IssueImport   Binding[IssueImportArgs, stateport.IssueImportResult] `tool:"issue_import" command:"issue import" flow:"true" access:"unscoped_admin" summary:"Import a complete issue file without overwriting records." desc:"Import a neutral JSON Lines file atomically. Validate with a dry run first; identical record-set replay reports already imported." mutation:"true" check:"issue_list"`
	IssueAppend   Binding[IssueAppendArgs, IssueResult]                 `tool:"issue_append" access:"push" summary:"Append investigation notes without replacing the issue body." desc:"Append notes without replacing the body; returns the new revision." mutation:"true" check:"issue_get"`
	IssueClose    Binding[IssueCloseArgs, IssueResult]                  `tool:"issue_close" summary:"Close an issue after recording its resolution." desc:"Close the issue after recording its resolution; returns its state." mutation:"true" check:"issue_get"`
	IssueCreate   Binding[IssueCreateArgs, IssueResult]                 `tool:"issue_create" post:"/api/issues" summary:"Create an issue with a title and body." desc:"Create a manual issue or milestone. A branch requires repo; due is YYYY-MM-DD. Retain its ID." mutation:"true" check:"issue_get"`
	IssueDelete   Binding[IssueDeleteArgs, IssueResult]                 `tool:"issue_delete" summary:"Delete an issue when retaining it is no longer appropriate." desc:"Delete an issue when retaining it is no longer appropriate. Refresh issue_list before choosing another record." mutation:"true" check:"issue_get"`
	IssueGet      Binding[IssueGetArgs, model.Issue]                    `tool:"issue_get" access:"push" summary:"Read an issue." desc:"Read without acquiring or renewing a lock. Use issue_lock to coordinate edits. Receipts show delivery: none, merged, released, or unknown on timeout. activity adds recent branch activity and the last MCP call of the lock owner." get:"/api/issues/{id}"`
	IssueGetMany  Binding[IssueGetManyArgs, IssueManyResult]            `tool:"issue_get_many" summary:"Read complete authorized issues in request order." desc:"Read complete issues in request order; refused rows require a narrower read."`
	IssueList     Binding[IssueListArgs, IssuePage]                     `tool:"issue_list" summary:"List authorized issue metadata before selecting full bodies." desc:"Use short_title, else title. Reuse filters with cursors. Each facet counts with its own filter removed. Agents count visible live claim labels per booked bridge, or one if idle. Recent traffic appears in activity."`
	IssueLock     Binding[IssueLockArgs, model.IssueLock]               `tool:"issue_lock" summary:"Lock an issue before a coordinated edit." desc:"Lock before editing an issue with another investigator; then issue_update with the current revision. It keeps agent, host and account, unverified, and shows only a run covering the issue." mutation:"true" check:"issue_get"`
	IssueReopen   Binding[IssueReopenArgs, IssueResult]                 `tool:"issue_reopen" summary:"Reopen an issue for further investigation." desc:"Reopen a previously closed issue for investigation; returns the resulting state." mutation:"true" check:"issue_get"`
	IssueTimeline Binding[IssueTimelineArgs, IssueTimeline]             `tool:"issue_timeline" get:"/api/issues/{id}/timeline" summary:"Read a milestone timeline." desc:"Read a dated milestone by owner and week, including overdue work."`
	IssueUpdate   Binding[IssueUpdateArgs, IssueResult]                 `tool:"issue_update" post:"/api/issues/update" summary:"Update an issue at its expected revision." desc:"Set milestones ([] clears) or due (empty clears); add/remove links atomically. Read issue_get after conflicts." mutation:"true" check:"issue_get"`
}
