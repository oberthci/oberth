package main

import (
	"encoding/json"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (s *flowSession) promotionFollowNotice(repo string, status apicontract.PromotionWaitResult, problem *publicerr.Error) error {
	command := publicerr.WaitCommand(repo, status.Promotion.ResultSHA)
	if s.options.json {
		var err error
		s.last, err = json.Marshal(struct {
			apicontract.PromotionWaitResult
			Status        string           `json:"status"`
			FollowNotice  *publicerr.Error `json:"follow_notice"`
			FollowCommand string           `json:"follow_command"`
		}{status, "promoted", problem, command})
		return err
	}
	return s.fact("Promoted; CI following stopped.\nfollow notice: %s\n%s\nfollow: %s", problem.Reason(), problem.Remedy(), command)
}
