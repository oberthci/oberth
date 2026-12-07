package main

import "github.com/oberthci/oberth/internal/apicontract"

func advanceFollowCursor(request *apicontract.RunLogsArgs, logs apicontract.LogResult, cursor *logCursor) error {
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
