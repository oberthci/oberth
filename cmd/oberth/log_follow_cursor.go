package main

import "github.com/oberthci/oberth/internal/apicontract"

func advanceFollowCursor(request *apicontract.RunLogsArgs, logs apicontract.LogResult, cursor *logCursor) error {
	if request.SourceOffset != nil {
		request.SourceOffset = new(logs.Meta.SourceOffset)
		request.SourceUID = logs.Meta.SourceUID
		request.SourceGeneration = new(logs.Meta.FollowGeneration)
		return nil
	}
	if tailSnapshot(*request) && cursor.offset == nil {
		cursor.tailEnd = logs.Meta.EndByteOffset
	}
	if err := advanceLogCursor(logs, cursor); err != nil {
		return err
	}
	if tailSnapshot(*request) && !logs.Meta.HasMore {
		request.Tail = new(false)
		cursor.offset = new(cursor.tailEnd)
	}
	return nil
}
