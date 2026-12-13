package assistpatch

// A live memory state may predate disk compaction by a different run's save.
// Restoring optional bodies from that state cannot erase a persisted unknown origin.
func inheritExportRestriction(current *Recovery, prior Recovery) {
	for _, part := range prior.ExportParts {
		if part.Reason == "" || len(part.Files) != 0 {
			continue
		}
		if len(current.ExportParts) == 0 {
			current.ExportParts = map[string]ExportPart{"": {Reason: part.Reason}}
		}
		for step, next := range current.ExportParts {
			next.Files, next.CheckedDigest = nil, ""
			if next.Reason == "" {
				next.Reason = part.Reason
			}
			current.ExportParts[step] = next
		}
		current.CheckedDigest = ""
		return
	}
}
